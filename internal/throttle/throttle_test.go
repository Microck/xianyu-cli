package throttle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// fakeClock advances only when the gate sleeps on it, and records the moment
// each sleep ends, so pacing is measured without real time passing.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	sends []time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.now = c.now.Add(d)
	}
	c.sends = append(c.sends, c.now)
	return nil
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newTestGate(t *testing.T) (*Gate, *fakeClock) {
	t.Helper()
	clock := &fakeClock{now: time.Now()}
	g := New(t.TempDir(), "https://h5api.m.goofish.com", Options{Clock: clock, Jitter: func() time.Duration { return 0 }})
	return g, clock
}

func TestWaitPacesRequests(t *testing.T) {
	g, clock := newTestGate(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := g.Wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	sends := clock.sends
	if len(sends) != 3 {
		t.Fatalf("sends = %d", len(sends))
	}
	for i := 1; i < len(sends); i++ {
		gap := sends[i].Sub(sends[i-1])
		if gap < DefaultInterval {
			t.Errorf("gap %d = %s, want at least %s", i, gap, DefaultInterval)
		}
	}
}

func TestIntervalFloor(t *testing.T) {
	g := New(t.TempDir(), "https://x", Options{Interval: 10 * time.Millisecond, Clock: &fakeClock{now: time.Now()}})
	if g.Interval() != MinInterval {
		t.Errorf("interval = %s, want the floor %s", g.Interval(), MinInterval)
	}
}

func TestBlockStopsRequests(t *testing.T) {
	g, clock := newTestGate(t)
	ctx := context.Background()
	if _, err := g.Block("test block", 0); err != nil {
		t.Fatal(err)
	}
	err := g.Wait(ctx)
	if err == nil {
		t.Fatal("expected the cooldown to refuse the request")
	}
	var xe *xianyu.Error
	if !errors.As(err, &xe) || xe.Kind != xianyu.KindBlocked {
		t.Fatalf("err = %v, want KindBlocked", err)
	}
	// Past the cooldown the gate opens again.
	clock.advance(Cooldown + time.Second)
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("after the cooldown: %v", err)
	}
}

func TestBlockKeepsTheLongerDeadline(t *testing.T) {
	g, clock := newTestGate(t)
	// A Retry-After longer than the default raises the cooldown; a later,
	// shorter block must not pull it back in.
	long, _ := g.Block("first", 10*time.Hour)
	if got, want := long.Round(time.Minute), 10*time.Hour; got != want {
		t.Fatalf("first block = %s, want %s", got, want)
	}
	clock.advance(time.Hour)
	longer, _ := g.Block("second", time.Minute)
	if got, want := longer.Round(time.Minute), 9*time.Hour; got != want {
		t.Fatalf("second block reported %s, want the %s still left on the first one", got, want)
	}
	st, err := g.Status()
	if err != nil {
		t.Fatal(err)
	}
	// The deadline itself must be the first block's, not a fresh short one.
	if want := clock.Now().Add(9 * time.Hour); !st.BlockedUntil.Equal(want) {
		t.Errorf("blocked until %v, want %v", st.BlockedUntil, want)
	}
	if st.Cause != "first" {
		t.Errorf("cause = %q, want the block that set the deadline", st.Cause)
	}
}

func TestStatusReportsTheCooldown(t *testing.T) {
	g, _ := newTestGate(t)
	if st, _ := g.Status(); st.Blocked {
		t.Fatal("no block expected yet")
	}
	if _, err := g.Block("why", 0); err != nil {
		t.Fatal(err)
	}
	st, err := g.Status()
	if err != nil {
		t.Fatal(err)
	}
	if !st.Blocked || st.Cause != "why" || st.Remaining == "" {
		t.Fatalf("status = %+v", st)
	}
}

func TestClearLiftsTheCooldown(t *testing.T) {
	g, _ := newTestGate(t)
	if _, err := g.Block("why", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := g.Wait(context.Background()); err != nil {
		t.Fatalf("after clear: %v", err)
	}
}

func TestBudgetStopsACommand(t *testing.T) {
	clock := &fakeClock{now: time.Now()}
	g := New(t.TempDir(), "https://x", Options{Clock: clock, Jitter: func() time.Duration { return 0 }, MaxRequests: 2})
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := g.Wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	err := g.Wait(ctx)
	var xe *xianyu.Error
	if !errors.As(err, &xe) || xe.Kind != xianyu.KindUsage {
		t.Fatalf("err = %v, want a usage error for the budget", err)
	}
	g.Reset()
	if err := g.Wait(ctx); err != nil {
		t.Fatalf("after reset: %v", err)
	}
}

func TestConfigErrorStopsEveryWait(t *testing.T) {
	err := errors.New("bad request_interval")
	g := New(t.TempDir(), "https://x", Options{Clock: &fakeClock{now: time.Now()}, Err: err})
	if got := g.Wait(context.Background()); !errors.Is(got, err) {
		t.Fatalf("Wait = %v, want the config error", got)
	}
	if g.Err() != err {
		t.Errorf("Err() = %v", g.Err())
	}
}

func TestCorruptStateIsAnError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	g := New(dir, "https://x", Options{Clock: &fakeClock{now: time.Now()}})
	g.path = path
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := g.Wait(context.Background()); err == nil {
		t.Fatal("expected a corrupt-state error")
	}
}

// A renewal block is read from the engine again by every command until the
// engine retries. It must not bring back a cooldown the user has lifted.
func TestEngineBlockCountsOnce(t *testing.T) {
	g, clock := newTestGate(t)
	retry := clock.Now().Add(10 * time.Minute)
	if left, err := g.EngineBlock("renewal", retry); err != nil || left != Cooldown {
		t.Fatalf("first block: left %s, err %v; want %s", left, err, Cooldown)
	}
	if _, err := g.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if left, err := g.EngineBlock("renewal", retry); err != nil || left != 0 {
		t.Fatalf("same block after clear: left %s, err %v; want 0", left, err)
	}
	if left, err := g.EngineBlock("renewal", retry.Add(time.Hour)); err != nil || left != Cooldown {
		t.Fatalf("new block: left %s, err %v; want %s", left, err, Cooldown)
	}
}
