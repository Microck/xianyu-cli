// Package throttle keeps the CLI from looking like a bot to Goofish's risk
// control (baxia, the RGV587 wall), which refuses requests that come too fast
// or keep coming after a challenge. Every process and profile on the machine
// shares one small JSON file in the XDG state dir, changed only under a file
// lock. It holds:
//
//   - the cooldown after a block: until it ends no request is sent at all;
//   - the earliest moment the next request may go out, so requests from
//     parallel processes queue behind one another instead of bursting.
//
// A Gate also counts one command's requests and stops it at MaxRequests.
package throttle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/filelock"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

const (
	// DefaultInterval is the gap between two requests unless config.toml's
	// request_interval says otherwise. The ecosystem's own politeness number
	// is 350 ms plus jitter; two seconds is the default here because a burst
	// is what trips the risk layer, not a slow trickle.
	DefaultInterval = 2 * time.Second
	// MinInterval is the floor for request_interval. Nothing the CLI does
	// needs to be faster, and below it the account starts looking automated.
	MinInterval = 350 * time.Millisecond
	// MaxJitter bounds the random extra added to every gap, so the requests
	// do not tick like a metronome.
	MaxJitter = 1 * time.Second
	// Cooldown is how long every process stays away after a block, unless the
	// server's Retry-After asks for longer. The ecosystem's advice is 2 to 6
	// hours; three sits inside it.
	Cooldown = 3 * time.Hour
	// MaxRequests is the most requests one command (one MCP tool call) may
	// send.
	MaxRequests = 40
	// lockWait bounds how long a process waits for another one's lock.
	lockWait = 30 * time.Second
	// maxQueue is the furthest a reserved slot can plausibly be ahead of now;
	// anything later is a clock jump or a hand-edited file and is ignored.
	maxQueue = 10 * time.Minute
	// FileName is the state file inside the state dir.
	FileName = "throttle.json"
)

// Clock is the time source; tests swap in a fake so pacing needs no real sleep.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// System is the real clock.
var System Clock = systemClock{}

// Options tune a Gate. Zero values mean the defaults.
type Options struct {
	// Interval is the gap between requests; below MinInterval it is raised.
	Interval time.Duration
	Clock    Clock
	// Jitter returns the random extra per gap, in [0, MaxJitter).
	Jitter func() time.Duration
	// MaxRequests overrides the per-command budget.
	MaxRequests int
	// Err, when set, is returned by every Wait: a broken request_interval in
	// config.toml stops the commands that would talk to Goofish, but not the
	// ones that fix the config.
	Err error
	// OnBlock, when set, runs after a cooldown is recorded, with the time left.
	// It is how one watched block reaches the session engine, so the engine's
	// own scheduler stops renewing for the same cooldown.
	OnBlock func(left time.Duration)
}

// Gate applies the shared state to one client. It implements xianyu.Gate.
type Gate struct {
	path     string
	base     string
	host     string
	interval time.Duration
	clock    Clock
	jitter   func() time.Duration
	max      int
	err      error
	onBlock  func(time.Duration)

	mu   sync.Mutex
	used int
}

var _ xianyu.Gate = (*Gate)(nil)

// New returns the gate for the gateway at base, keeping its state in dir.
func New(dir, base string, o Options) *Gate {
	g := &Gate{path: filepath.Join(dir, FileName), base: base, host: hostOf(base), interval: o.Interval, clock: o.Clock, jitter: o.Jitter, max: o.MaxRequests, err: o.Err, onBlock: o.OnBlock}
	if g.interval == 0 {
		g.interval = DefaultInterval
	}
	g.interval = max(g.interval, MinInterval)
	if g.clock == nil {
		g.clock = System
	}
	if g.jitter == nil {
		g.jitter = func() time.Duration { return rand.N(MaxJitter) }
	}
	if g.max == 0 {
		g.max = MaxRequests
	}
	return g
}

func hostOf(base string) string {
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Host
	}
	return base
}

// Path is the shared state file.
func (g *Gate) Path() string { return g.path }

// Interval is the effective gap between requests.
func (g *Gate) Interval() time.Duration { return g.interval }

// Err is the configuration error that makes every request fail, if any.
func (g *Gate) Err() error { return g.err }

// state is the file. Sites are keyed by host.
type state struct {
	Sites map[string]*site `json:"sites"`
}

type site struct {
	BlockedAt    time.Time `json:"blocked_at,omitzero"`
	BlockedUntil time.Time `json:"blocked_until,omitzero"`
	BlockCause   string    `json:"block_cause,omitempty"`
	LastRequest  time.Time `json:"last_request,omitzero"`
	// EngineRetry is the retry time of the last block EngineBlock counted.
	EngineRetry time.Time `json:"engine_retry,omitzero"`
}

// load reads the file; a missing one is an empty state. A corrupt one is an
// error rather than a fresh start: silently dropping it would also drop an
// active cooldown.
func (g *Gate) load() (*state, error) {
	st := &state{Sites: map[string]*site{}}
	raw, err := os.ReadFile(g.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, st); err != nil {
		return nil, fmt.Errorf("%s is corrupt (%v). Run `xianyu cooldown clear` to reset it", g.path, err)
	}
	if st.Sites == nil {
		st.Sites = map[string]*site{}
	}
	return st, nil
}

// site returns this gate's entry, read without the lock. The file is only
// ever replaced by rename, so a reader sees a whole old or new version.
func (g *Gate) site() (site, error) {
	st, err := g.load()
	if err != nil {
		return site{}, err
	}
	if s := st.Sites[g.host]; s != nil {
		return *s, nil
	}
	return site{}, nil
}

// update runs fn on this site's entry under the lock and saves when fn
// reports a change. reset starts from an empty state when the file is
// unreadable (only `cooldown clear` asks for that).
func (g *Gate) update(ctx context.Context, reset bool, fn func(s *site) bool) error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	lock, err := filelock.Acquire(ctx, g.path+".lock")
	if err != nil {
		return fmt.Errorf("waiting for %s.lock: %w", g.path, err)
	}
	defer filelock.Release(lock)
	st, err := g.load()
	if err != nil {
		if !reset {
			return err
		}
		st = &state{Sites: map[string]*site{}}
	}
	s := st.Sites[g.host]
	if s == nil {
		s = &site{}
		st.Sites[g.host] = s
	}
	if !fn(s) {
		return nil
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(g.path, append(raw, '\n'), 0o600)
}

// Wait implements xianyu.Gate: it refuses during a cooldown or past the
// budget, otherwise reserves the next free slot for this host and sleeps until
// it comes. Slots are reserved under the lock, so parallel processes line up
// instead of all firing at once.
func (g *Gate) Wait(ctx context.Context) error {
	if g.err != nil {
		return g.err
	}
	g.mu.Lock()
	g.used++
	used := g.used
	g.mu.Unlock()
	if used > g.max {
		return &xianyu.Error{Kind: xianyu.KindUsage, Msg: fmt.Sprintf("this command reached the limit of %d requests to goofish and stopped, so the session does not get flagged as automated. Ask for less at once (fewer pages)", g.max)}
	}
	var slot time.Time
	var refused error
	err := g.update(ctx, false, func(s *site) bool {
		now := g.clock.Now()
		if now.Before(s.BlockedUntil) {
			refused = g.cooldownError(*s, now)
			return false
		}
		// The gap is measured from the last reserved slot with this
		// process's interval, so a changed request_interval applies at once.
		slot = now
		last := s.LastRequest
		// A slot far beyond any queue means a clock jump or a hand-edited
		// file; it must not stall every command.
		if last.After(now.Add(maxQueue)) {
			last = time.Time{}
		}
		if next := last.Add(g.interval + g.jitter()); !last.IsZero() && next.After(slot) {
			slot = next
		}
		s.LastRequest = slot
		return true
	})
	if err != nil {
		return err
	}
	if refused != nil {
		return refused
	}
	if err := g.clock.Sleep(ctx, slot.Sub(g.clock.Now())); err != nil {
		return err
	}
	// Another process may have been blocked while this one waited.
	return g.Check()
}

// Block implements xianyu.Gate: it starts (or keeps, if longer) the host's
// cooldown.
func (g *Gate) Block(cause string, retryAfter time.Duration) (time.Duration, error) {
	now := g.clock.Now()
	until := now.Add(max(Cooldown, retryAfter))
	err := g.update(context.Background(), false, func(s *site) bool {
		if s.BlockedUntil.After(until) {
			until = s.BlockedUntil
		} else {
			s.BlockedAt, s.BlockedUntil, s.BlockCause = now, until, cause
		}
		return true
	})
	left := until.Sub(now)
	if err == nil && g.onBlock != nil {
		g.onBlock(left)
	}
	return left, err
}

// EngineBlock records a block the session engine met during a renewal of its
// own. retry is when the engine tries again, which also identifies the block:
// commands read it from the engine for as long as the engine waits, and it must
// count once, or `cooldown clear` would not last. It returns the cooldown left,
// zero for a block that was already counted and lifted.
func (g *Gate) EngineBlock(cause string, retry time.Time) (time.Duration, error) {
	now := g.clock.Now()
	counted := false
	var until time.Time
	err := g.update(context.Background(), false, func(s *site) bool {
		if retry.After(now) && retry.After(s.EngineRetry) {
			counted = true
			s.EngineRetry = retry
			if s.BlockedUntil.Before(retry) {
				s.BlockedAt, s.BlockedUntil, s.BlockCause = now, now.Add(max(Cooldown, retry.Sub(now))), cause
			}
		}
		until = s.BlockedUntil
		return counted
	})
	left := max(until.Sub(now), 0)
	if err == nil && counted && g.onBlock != nil {
		g.onBlock(left)
	}
	return left, err
}

func (g *Gate) cooldownError(s site, now time.Time) error {
	left := s.BlockedUntil.Sub(now)
	msg := fmt.Sprintf("goofish blocked requests from this machine at %s, so the cli will not contact %s until %s (%s left): every request before then extends the block. Stop running xianyu commands for a while",
		stamp(s.BlockedAt), g.host, stamp(s.BlockedUntil), xianyu.FormatWait(left))
	return &xianyu.Error{Kind: xianyu.KindBlocked, Msg: msg, Suggest: xianyu.BlockAdvice(g.base, left)}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "an unknown time"
	}
	return t.Local().Format("2006-01-02 15:04 MST")
}

// Reset starts a fresh request budget.
func (g *Gate) Reset() {
	g.mu.Lock()
	g.used = 0
	g.mu.Unlock()
}

// Exhausted reports that the budget is spent: the next Wait would refuse.
func (g *Gate) Exhausted() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.used >= g.max
}

// Check returns the cooldown error while the host is cooling down and nil
// otherwise. It sends nothing and takes no slot or budget.
func (g *Gate) Check() error {
	s, err := g.site()
	if err != nil {
		return err
	}
	if now := g.clock.Now(); now.Before(s.BlockedUntil) {
		return g.cooldownError(s, now)
	}
	return nil
}

// Status is the host's cooldown as `xianyu cooldown`, `doctor` and
// `auth status` show it.
type Status struct {
	Host            string     `json:"host"`
	Blocked         bool       `json:"blocked"`
	BlockedAt       *time.Time `json:"blocked_at,omitempty"`
	BlockedUntil    *time.Time `json:"blocked_until,omitempty"`
	Remaining       string     `json:"remaining,omitempty"`
	Cause           string     `json:"cause,omitempty"`
	RequestInterval string     `json:"request_interval"`
	File            string     `json:"file"`
}

// Status reads the host's cooldown without touching the network.
func (g *Gate) Status() (Status, error) {
	s, err := g.site()
	if err != nil {
		return Status{Host: g.host, RequestInterval: g.interval.String(), File: g.path}, err
	}
	return g.status(s), nil
}

// Cooldown is the host's running cooldown, or zero when the host is free. The
// CLI has one gateway, so it asks about its own host rather than enumerating
// the file: a cooldown for another host is not this invocation's to hold.
func (g *Gate) Cooldown() (time.Time, error) {
	s, err := g.site()
	if err != nil {
		return time.Time{}, err
	}
	if now := g.clock.Now(); now.Before(s.BlockedUntil) {
		return s.BlockedUntil, nil
	}
	return time.Time{}, nil
}

// HoldCooldown runs fn with the host's remaining cooldown while it holds the
// state lock, so no process can start or clear a cooldown until fn returns. A
// free host is passed as a zero duration.
func (g *Gate) HoldCooldown(ctx context.Context, fn func(left time.Duration) error) error {
	if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	lock, err := filelock.Acquire(ctx, g.path+".lock")
	if err != nil {
		return fmt.Errorf("waiting for %s.lock: %w", g.path, err)
	}
	defer filelock.Release(lock)
	until, err := g.Cooldown()
	if err != nil {
		return err
	}
	return fn(time.Until(until))
}

func (g *Gate) status(s site) Status {
	st := Status{Host: g.host, RequestInterval: g.interval.String(), File: g.path}
	now := g.clock.Now()
	if now.Before(s.BlockedUntil) {
		at, until := s.BlockedAt, s.BlockedUntil
		st.Blocked, st.BlockedAt, st.BlockedUntil = true, &at, &until
		st.Remaining, st.Cause = xianyu.FormatWait(until.Sub(now)), s.BlockCause
	}
	return st
}

// Clear lifts the host's cooldown, the only way to end one early, and returns
// the host's state as it now is. The cooldown it lifted is read separately, so a
// caller does not print the old block as the current one. An unreadable file is
// reset.
func (g *Gate) Clear(ctx context.Context) (Status, error) {
	err := g.update(ctx, true, func(s *site) bool {
		s.BlockedAt, s.BlockedUntil, s.BlockCause = time.Time{}, time.Time{}, ""
		return true
	})
	if err != nil {
		return Status{Host: g.host, RequestInterval: g.interval.String(), File: g.path}, err
	}
	return g.Status()
}
