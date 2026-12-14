package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/Microck/galleton/cookiefile"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/galleton"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// managedAccount is the logged-in profile as a xianyu.Account. Every request
// carrying the account's cookies goes through the Galleton daemon: it attaches
// them, keeps whatever the gateway sets (the mtop token rotates constantly),
// and is the only party that ever holds a cookie. The CLI reads the Cookie
// header back to sign in-process.
type managedAccount struct {
	mu      sync.Mutex
	app     *App
	id      string
	userID  string
	checked bool
}

func (m *managedAccount) client(ctx context.Context) (*galleton.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.app.galletonClient(ctx)
	if err != nil {
		return nil, managedError(err)
	}
	if m.checked {
		return c, nil
	}
	if _, err := c.Status(ctx, m.id); err != nil {
		return nil, managedError(err)
	}
	m.checked = true
	// Sessions a login replaced are deleted on the first attach, after the
	// profile that names them is committed.
	if s := m.app.Creds.Profiles[m.app.Profile]; len(s.Replaced) > 0 {
		if deleted := m.app.forgetReplaced(ctx, c, s.Replaced); len(deleted) > 0 {
			m.app.acknowledge(ctx, deleted)
		}
	}
	return c, nil
}

// Send performs one mtop request through the daemon, after the local admission
// check: the daemon relays the request, so its own pause is the second line of
// defence, not the first.
func (m *managedAccount) Send(ctx context.Context, method, rawURL string, header http.Header, body []byte) (int, http.Header, []byte, error) {
	if err := m.app.admit(ctx); err != nil {
		return 0, nil, nil, err
	}
	c, err := m.client(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	flat := make(map[string]string, len(header))
	for k, v := range header {
		if len(v) > 0 {
			flat[k] = v[0]
		}
	}
	resp, err := c.Request(ctx, m.id, method, rawURL, flat, body)
	if err != nil {
		return 0, nil, nil, m.engineError(ctx, err)
	}
	return resp.Status, resp.Headers, resp.Body, nil
}

// CookieHeader returns the Cookie header the daemon would attach for the
// gateway. The signer reads `_m_h5_tk` out of it; the CLI never stores it.
//
// Galleton's headers call runs `ensure`, so it can send a renewal. The cooldown
// is therefore checked before it: during a cooldown no engine RPC that can
// renew is made, even from an invocation that already holds a lease.
func (m *managedAccount) CookieHeader(ctx context.Context) (string, error) {
	if err := m.app.admit(ctx); err != nil {
		return "", err
	}
	c, err := m.client(ctx)
	if err != nil {
		return "", err
	}
	headers, err := c.Headers(ctx, m.id, m.app.Client.Base)
	if err != nil {
		return "", m.engineError(ctx, err)
	}
	cookie := headers["Cookie"]
	if xianyu.CookieValue(cookie, "cookie2") == "" {
		return "", &xianyu.Error{Kind: xianyu.KindAuth, Reason: "session_missing", Msg: "the session engine no longer has the required session cookie. Run `xianyu auth login` again"}
	}
	return cookie, nil
}

// Renew rotates the mtop token through the daemon's scheduler.
func (m *managedAccount) Renew(ctx context.Context) error {
	c, err := m.client(ctx)
	if err != nil {
		return err
	}
	if _, err := c.Refresh(ctx, m.id); err != nil {
		return m.engineError(ctx, err)
	}
	_, err = m.CookieHeader(ctx)
	return err
}

// UserID is the account's unb, recorded at login.
func (m *managedAccount) UserID() string { return m.userID }

// admit refuses a request locally during a cooldown, before any engine call that
// can renew. Galleton's headers call runs `ensure`, so a request that arrived
// after Gate.Wait but before an engine RPC could otherwise send a renewal. It
// spends no budget slot and reserves none: the paced attempt is charged once,
// by the client, right before the wire.
func (a *App) admit(ctx context.Context) error {
	if a.Gate == nil {
		return ctx.Err()
	}
	if err := a.Gate.Check(); err != nil {
		return err
	}
	return ctx.Err()
}

// engineError is managedError for request and renewal failures. When the risk
// layer blocked the engine's own renewal, the CLI starts the same shared
// cooldown (and engine pause) as for a block it saw itself.
func (m *managedAccount) engineError(ctx context.Context, err error) error {
	var apiErr *galleton.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "upstream_blocked" {
		return managedError(err)
	}
	what := "goofish's anti-bot system blocked the session engine's token renewal"
	e := &xianyu.Error{Kind: xianyu.KindBlocked, Status: apiErr.Status, Endpoint: "POST " + xianyu.EPHomeFeed.String()}
	retry := time.Duration(0)
	if !apiErr.RetryAt.IsZero() {
		retry = time.Until(apiErr.RetryAt)
	}
	wait, berr := m.app.Gate.Block(what, retry)
	e.Msg = what + ". Stop running xianyu commands: the cli will not contact goofish for the next " + xianyu.FormatWait(wait) + ". " + xianyu.BlockHint
	if berr != nil {
		e.Msg += fmt.Sprintf(" (the cooldown could not be saved: %v)", berr)
	}
	if wait > 0 {
		// The block the engine reported must reach the engine's own provider:
		// the scheduler would otherwise renew again before the cooldown ends.
		if perr := m.app.reconcileCooldown(ctx, m.app.sessionClient, false); perr != nil {
			e.Msg += fmt.Sprintf(" (the session engine could not be paused: %v)", perr)
		}
	}
	e.Suggest = xianyu.BlockAdvice(m.app.Client.Base, wait)
	return e
}

// status reads the daemon's view of the session without renewing it.
func (m *managedAccount) status(ctx context.Context) (galleton.Metadata, error) {
	c, err := m.client(ctx)
	if err != nil {
		return galleton.Metadata{}, err
	}
	meta, err := c.Status(ctx, m.id)
	if err != nil {
		return meta, managedError(err)
	}
	return meta, nil
}

// managedError maps a daemon failure onto the CLI's error kinds.
func managedError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ve *xianyu.Error
	if errors.As(err, &ve) {
		return err
	}
	e := &xianyu.Error{Kind: xianyu.KindNetwork, Msg: err.Error()}
	var apiErr *galleton.Error
	if !errors.As(err, &apiErr) {
		return e
	}
	e.Status = apiErr.Status
	until := ""
	if !apiErr.RetryAt.IsZero() {
		until = " until " + apiErr.RetryAt.Local().Format("2006-01-02 15:04 MST")
	}
	switch {
	case apiErr.Code == "reauth_required":
		e.Reason = apiErr.Code
		e.Kind = xianyu.KindAuth
		e.Msg = "the session engine requires a fresh login. Run `xianyu auth login` again"
	case apiErr.Code == "renewal_uncertain":
		e.Kind = xianyu.KindAuth
		e.Reason = apiErr.Code
		e.Msg = "the engine paused because it could not confirm renewal. Session expiry is unknown"
		e.Suggest = []string{"xianyu auth service status"}
	case apiErr.Code == "protocol_error":
		e.Kind = xianyu.KindAPIChanged
		e.Msg = fmt.Sprintf("the session engine returned HTTP %d (protocol_error): the renewal response did not match its adapter. Inspect the engine and its adapter before reconnecting", apiErr.Status)
		e.Suggest = []string{"xianyu auth service status", "xianyu auth status --check"}
	case apiErr.Status == http.StatusNotFound:
		e.Kind = xianyu.KindGeneric
		e.Msg = "the session engine returned HTTP 404 (" + apiErr.Code + "): the requested session, provider or endpoint was not found"
		e.Suggest = []string{"xianyu auth service status", "xianyu auth status"}
	case apiErr.Code == "provider_paused":
		e.Kind = xianyu.KindBlocked
		e.Msg = "the session engine is paused after a block by goofish" + until + "; nothing is sent meanwhile. See `xianyu cooldown`"
		e.Suggest = []string{"xianyu cooldown"}
	case apiErr.Code == "upstream_blocked" || apiErr.Code == "retry_later" || apiErr.Status == http.StatusTooManyRequests:
		e.Kind = xianyu.KindBlocked
		e.Msg = "the session engine is waiting before it contacts goofish again" + until + ". Stop running xianyu commands meanwhile"
	case apiErr.Code == "configuration_error":
		e.Kind = xianyu.KindAuth
		e.Reason = apiErr.Code
		e.Msg = "the session engine configuration changed. Check the profile and service configuration"
	case apiErr.Code == "upstream_request_failed":
		e.Msg = "the request reached goofish, or may have, but no answer came back. It was not retried, because it may have taken effect; check before running it again"
	case apiErr.Code == "body_too_large" || apiErr.Code == "response_too_large":
		e.Kind = xianyu.KindGeneric
		e.Msg = "the request or goofish's answer exceeds the session engine's size limit"
	case apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden:
		e.Kind = xianyu.KindAuth
		e.Reason = "engine_access"
		e.Msg = "the session engine rejected local access; check its api.token and the profile's origin"
	case apiErr.Status < 500:
		e.Kind = xianyu.KindGeneric
		e.Msg = "the session engine rejected the request (" + apiErr.Code + ")"
	default:
		e.Msg = "the session engine could not complete the operation (" + apiErr.Code + "); inspect it with `xianyu auth service status` before retrying"
	}
	return e
}

// newSessionID names one login's daemon session: namespaced by credentials
// file and profile, so separate CLI homes sharing an external daemon never
// collide, plus a random part, so a new login never overwrites the session it
// replaces.
func (a *App) newSessionID(profile string) (string, error) {
	path, err := filepath.Abs(a.Paths.CredentialsFile)
	if err != nil {
		path = filepath.Clean(a.Paths.CredentialsFile)
	}
	sum := sha256.Sum256([]byte(path + "\x00" + profile))
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("xianyu-%x-%x", sum[:20], nonce), nil
}

// sessionDir holds the bundled daemon's encrypted vault, next to credentials.toml.
func (a *App) sessionDir() string {
	return filepath.Join(filepath.Dir(a.Paths.CredentialsFile), "galleton")
}

// engineSetup is the daemon configuration this invocation needs: the goofish
// adapter and the proxy all renewals and account requests must leave through.
// The adapter names the proxy variable; the URL travels in the host's
// environment, so a proxy with credentials never lands in adapters.json.
func (a *App) engineSetup() (galleton.Setup, error) {
	if a.Proxy.Err != nil {
		return galleton.Setup{}, a.Proxy.Err
	}
	if a.Gate == nil {
		return galleton.Setup{}, errors.New("no request gate; the client was not set up")
	}
	// Only a broken engine setting stops the engine. A config.toml that cannot
	// be read leaves the proxy and interval at their defaults, which the login
	// path tolerates so the file can be repaired afterwards.
	if err := a.Gate.Err(); err != nil && a.cfgErr == nil {
		return galleton.Setup{}, err
	}
	adapter, err := xianyu.Adapter(a.Proxy.URL != nil, a.Gate.Interval())
	if err != nil {
		return galleton.Setup{}, err
	}
	proxy := ""
	if a.Proxy.URL != nil {
		proxy = a.Proxy.URL.String()
	}
	return galleton.Setup{Adapter: adapter, Proxy: proxy}, nil
}

// galletonClient is this invocation's lease on the engine, starting it when it
// is not running.
func (a *App) galletonClient(ctx context.Context) (*galleton.Client, error) {
	if a.sessionClient != nil {
		return a.sessionClient, nil
	}
	if galleton.Configured() {
		c, err := galleton.FromEnv()
		if err != nil {
			return nil, err
		}
		if err := a.reconcileCooldown(ctx, c, false); err != nil {
			c.Close()
			return nil, err
		}
		a.deleteQueued(ctx, c)
		a.sessionClient = c
		return c, nil
	}
	c, err := a.openEngine(ctx, a.sessionDir())
	if err != nil {
		return nil, err
	}
	a.sessionClient = c
	return c, nil
}

// openEngine attaches to the engine in dir, starting it if needed, and pauses
// it for any running cooldown. During a cooldown it is only attached to, never
// started.
func (a *App) openEngine(ctx context.Context, dir string) (*galleton.Client, error) {
	setup, err := a.engineSetup()
	if err != nil {
		return nil, err
	}
	setup.MayLaunch = func() error {
		running, err := a.cooldownRunning()
		if err != nil {
			return err
		}
		if running {
			return &engineHeldError{&xianyu.Error{Kind: xianyu.KindBlocked, Msg: "a cooldown is running, so the session engine stays stopped until it ends. Check `xianyu cooldown`"}}
		}
		return nil
	}
	// The daemon starts with every provider paused for its launch hold. This
	// invocation ends that hold under the state lock, so a block recorded
	// meanwhile keeps its provider paused instead of being overwritten.
	setup.Launched = func(c *galleton.Client) error {
		a.deleteQueued(ctx, c)
		return a.reconcileCooldown(ctx, c, true)
	}
	c, err := galleton.Open(ctx, dir, setup)
	if err != nil {
		return nil, err
	}
	if err := a.reconcileCooldown(ctx, c, false); err != nil {
		c.Close()
		return nil, err
	}
	a.deleteQueued(ctx, c)
	return c, nil
}

// reconcileCooldown makes the engine's pause match the shared cooldown. It is
// the one place a cooldown and a provider meet: goofish has exactly one
// provider, so there is no map to build and no provider name to look up.
//
// hold, when true, also serializes against a Block landing elsewhere: the
// launch hold and `cooldown clear` take the state lock while they pause or
// resume, so a block that races with either is ordered, not lost.
func (a *App) reconcileCooldown(ctx context.Context, c *galleton.Client, hold bool) error {
	apply := func(left time.Duration) error {
		if left > 0 {
			if err := c.Pause(ctx, xianyu.Provider, left); err != nil {
				return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", a.Client.Host(), managedError(err))
			}
			return nil
		}
		if err := c.Resume(ctx, xianyu.Provider); err != nil {
			return fmt.Errorf("could not release the session engine's pause on %s: %w", a.Client.Host(), managedError(err))
		}
		return nil
	}
	if !hold {
		until, err := a.Gate.Cooldown()
		if err != nil {
			return err
		}
		left := time.Duration(0)
		if !until.IsZero() {
			left = time.Until(until)
		}
		return apply(left)
	}
	return a.Gate.HoldCooldown(ctx, apply)
}

// cooldownRunning reports whether a cooldown covers this host, so a launcher
// can refuse to start the engine during it.
func (a *App) cooldownRunning() (bool, error) {
	until, err := a.Gate.Cooldown()
	return !until.IsZero(), err
}

// engineHeldError is openEngine refusing to start the engine during a cooldown.
type engineHeldError struct{ err *xianyu.Error }

func (e *engineHeldError) Error() string { return e.err.Error() }
func (e *engineHeldError) Unwrap() error { return e.err }

// engineForCooldown is the engine to pause or resume: this invocation's lease
// when it has one, else an engine that is already running (none is started only
// to lift a pause). A nil client means there is nothing to reconcile.
func (a *App) engineForCooldown(ctx context.Context) *galleton.Client {
	if a.sessionClient != nil {
		return a.sessionClient
	}
	if a.Gate == nil {
		return nil
	}
	if a.Account != nil {
		c, err := a.galletonClient(ctx)
		var held *engineHeldError
		if err != nil {
			_ = held
			return nil
		}
		return c
	}
	if galleton.Configured() {
		c, err := galleton.FromEnv()
		if err != nil {
			return nil
		}
		return c
	}
	c, err := galleton.IfRunning(ctx, a.sessionDir())
	if err != nil {
		return nil
	}
	return c
}

// dropProfileSession removes a profile from credentials.toml and then deletes
// its engine sessions. The file is written first, with the session ids moved
// to the pending queue, so the file never names a session the engine already
// deleted. It does not log the browser out.
func (a *App) dropProfileSession(ctx context.Context, profile string) error {
	creds, err := a.credStore().Drop(ctx, profile)
	if err != nil {
		return err
	}
	a.Creds = creds
	return a.deleteQueued(ctx, nil)
}

// deleteQueued deletes every session in the pending queue through c, or
// through a client it opens when c is nil, and acknowledges the ones that are
// gone. It returns nil when nothing queued is left, and an error when some
// could not be deleted (they stay queued and are retried on the next attach).
func (a *App) deleteQueued(ctx context.Context, c *galleton.Client) error {
	if len(a.Creds.Forget) == 0 {
		return nil
	}
	if c == nil {
		var err error
		c, err = a.galletonClient(ctx)
		var held *engineHeldError
		if errors.As(err, &held) {
			fmt.Fprintf(a.Stderr, "xianyu: the session engine stays stopped during the cooldown; it deletes the logged-out session when it next starts\n")
			return nil
		}
		if err != nil {
			return fmt.Errorf("the profile is logged out here, but its session is still in the session engine and is deleted by the next command that reaches it: %w", managedError(err))
		}
	}
	var deleted []string
	for _, id := range a.Creds.Forget {
		if err := c.Forget(ctx, id); err != nil {
			fmt.Fprintf(a.Stderr, "xianyu: could not remove the logged-out session %s from the engine yet (it is retried later): %v\n", id, managedError(err))
			continue
		}
		deleted = append(deleted, id)
	}
	return a.acknowledge(ctx, deleted)
}

// acknowledge drops ids from both deletion queues once the engine has deleted
// them, under a fresh store transaction: a concurrent login or logout may have
// queued more in the meantime.
func (a *App) acknowledge(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	creds, err := a.credStore().Acknowledge(ctx, ids)
	if err != nil {
		fmt.Fprintf(a.Stderr, "xianyu: could not record the logged-out sessions left to remove: %v\n", err)
		return nil
	}
	a.Creds = creds
	return nil
}

// hasCookie reports whether a cookie list carries a non-empty value for name.
func hasCookie(list []cookiefile.Cookie, name string) bool {
	for _, c := range list {
		if c.Name == name && c.Value != "" {
			return true
		}
	}
	return false
}

// importSession imports a cookie set into the daemon under a new session ID,
// validates it with a real mtop call, and only then points the profile at it
// and deletes the session it replaces. A login that fails leaves the previous
// session as it was. The account id and nickname come from that validating
// call, never from the export: a cookie set can carry an id whose session has
// died, and recording that profile would only fail later.
func (a *App) importSession(ctx context.Context, cookies []cookiefile.Cookie) error {
	for _, c := range cookies {
		a.Client.RedactCookie(c.Value)
	}
	if !hasCookie(cookies, "unb") {
		return output.Usagef("the cookies have no `unb` (account id): export the cookies of a logged-in goofish.com tab, or run `xianyu auth login` for the qr flow")
	}
	if !hasCookie(cookies, "cookie2") {
		return output.Usagef("the cookies have no `cookie2` (session), so they are not from a logged-in tab")
	}
	id, err := a.newSessionID(a.Profile)
	if err != nil {
		return err
	}
	previous := a.Creds.Profiles[a.Profile].GalletonID
	pending := []string{}
	if previous != "" && previous != id {
		pending = append(pending, previous)
	}
	c, err := a.galletonClient(ctx)
	if err != nil {
		return managedError(err)
	}
	in := galleton.Credentials{Provider: xianyu.Provider, CookieOrigin: xianyu.Origins[0], Cookies: cookies}
	// The daemon renews an imported session right away. That renewal is a
	// request to goofish like any other, so it waits for the gate.
	if err := a.Gate.Wait(ctx); err != nil {
		return err
	}
	forget := func(id string) {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := c.Forget(cleanup, id); err != nil {
			fmt.Fprintf(a.Stderr, "xianyu: could not remove the unconfirmed session %s from the engine: %v\n", id, managedError(err))
		}
	}
	if _, err := c.Connect(ctx, id, in); err != nil {
		forget(id)
		return managedError(err)
	}
	a.Account = &managedAccount{app: a, id: id, checked: true}
	a.Client.Account = a.Account
	// Always prove the session with a real mtop call, even when the export
	// named an unb: a cookie set can carry an id whose session has died, and
	// recording that profile would only fail later.
	me, merr := a.Client.Me(ctx)
	if merr != nil {
		forget(id)
		return merr
	}
	a.Account.userID = me.ID
	entry := config.Session{GalletonID: id, UserID: me.ID, Login: me.Nick, UpdatedAt: time.Now().UTC()}
	creds, err := a.credStore().Login(ctx, a.Profile, entry, pending)
	if err != nil {
		forget(id)
		return fmt.Errorf("credentials.toml could not be saved, so the profile keeps its previous session: %w", err)
	}
	a.Creds = creds
	// The default profile is chosen after the commit. The two files commit
	// separately and neither may pretend the other landed: a selection that
	// cannot be written is a warning, and the login itself stays valid.
	if a.Cfg.DefaultProfile == "" {
		changed, cerr := a.profileStore().SetDefaultProfile(ctx, a.Profile)
		if changed {
			a.Cfg.DefaultProfile = a.Profile
		}
		if cerr != nil {
			fmt.Fprintf(a.Stderr, "xianyu: the session is stored, but the default profile could not be selected in config.toml (run `xianyu profile use %s`): %v\n", a.Profile, cerr)
		}
	}
	if deleted := a.forgetReplaced(ctx, c, pending); len(deleted) > 0 {
		a.acknowledge(ctx, deleted)
	}
	return nil
}

// forgetReplaced deletes the sessions a login replaced and returns the ids the
// engine confirmed gone. The queue itself is acknowledged separately, under a
// fresh store transaction, so a failure here leaves the ids queued for retry.
func (a *App) forgetReplaced(ctx context.Context, c *galleton.Client, ids []string) []string {
	var deleted []string
	for _, id := range ids {
		if err := c.Forget(ctx, id); err != nil {
			fmt.Fprintf(a.Stderr, "xianyu: could not remove the replaced session %s from the engine yet (it is retried later): %v\n", id, managedError(err))
			continue
		}
		deleted = append(deleted, id)
	}
	return deleted
}
