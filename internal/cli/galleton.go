package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	galleton "github.com/Microck/galleton/client"
	"github.com/Microck/galleton/cookiefile"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/throttle"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// galletonRelease pins the session engine: one Galleton version and the checksum
// of its program for every system. It comes from the Galleton release that go.mod
// names; update both together.
//
//go:embed galleton.json
var galletonRelease []byte

// managedAccount is the logged-in profile as a xianyu.Account. Every request
// carrying the account's cookies goes through the session engine: it attaches
// them, keeps whatever the gateway sets (the mtop token rotates constantly),
// and is the only party that ever holds a cookie. The CLI reads the Cookie
// header back to sign in-process.
type managedAccount struct {
	mu      sync.Mutex
	app     *App
	id      string
	userID  string
	checked bool
	// replace moves the saved logins to this invocation's proxy.
	replace bool
}

func (m *managedAccount) client(ctx context.Context) (*galleton.Client, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.app.sessionClient == nil && !m.app.galletonPresent() {
		// Only a login installs the engine. Without it there is no session.
		return nil, m.missing()
	}
	c, err := m.app.galletonClient(ctx, m.replace)
	if err != nil {
		return nil, managedError(err)
	}
	if m.checked {
		return c, nil
	}
	if _, err := c.Status(ctx, m.id); isNotFound(err) {
		return nil, m.missing()
	} else if err != nil {
		return nil, managedError(err)
	}
	m.checked = true
	// Connecting may have revealed a block the engine met on its own.
	return c, m.app.admit(ctx)
}

func (m *managedAccount) missing() error {
	return &xianyu.Error{Kind: xianyu.KindAuth, Reason: "session_missing", Msg: "the session engine no longer has this session. Run `xianyu auth login` again"}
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
		return 0, nil, nil, m.engineError(err)
	}
	return resp.Status, resp.Headers, resp.Body, nil
}

// CookieHeader returns the Cookie header the daemon would attach for the
// gateway. The signer reads `_m_h5_tk` out of it; the CLI never stores it.
//
// Galleton's headers call runs `ensure`, so it can send a renewal. The cooldown
// is therefore checked before it: during a cooldown no engine RPC that can
// renew is made.
func (m *managedAccount) CookieHeader(ctx context.Context) (string, error) {
	if err := m.app.admit(ctx); err != nil {
		return "", err
	}
	c, err := m.client(ctx)
	if err != nil {
		return "", err
	}
	auth, err := c.Headers(ctx, m.id, m.app.Client.Base)
	if err != nil {
		return "", m.engineError(err)
	}
	cookie := auth.Headers["Cookie"]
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
		return m.engineError(err)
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
// cooldown (and with it the engine pause) as for a block it saw itself.
func (m *managedAccount) engineError(err error) error {
	var apiErr *galleton.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "upstream_blocked" {
		return managedError(err)
	}
	what := "goofish's anti-bot system blocked the session engine's token renewal"
	e := &xianyu.Error{Kind: xianyu.KindBlocked, Status: apiErr.Status, Endpoint: "POST " + xianyu.EPHomeFeed.String()}
	wait, berr := m.app.Gate.EngineBlock(what, retryAt(apiErr))
	e.Msg = what + ". Stop running xianyu commands: the cli will not contact goofish for the next " + xianyu.FormatWait(wait) + ". " + xianyu.BlockHint
	if berr != nil {
		e.Msg += fmt.Sprintf(" (the cooldown could not be saved: %v)", berr)
	}
	e.Suggest = xianyu.BlockAdvice(m.app.Client.Base, wait)
	return e
}

// retryAt is when the engine contacts goofish again, zero when it did not say.
func retryAt(e *galleton.Error) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, e.RetryAt)
	return t
}

func isNotFound(err error) bool {
	var e *galleton.Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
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

// errOtherProxy refuses to send a saved login through an address that the user
// did not choose for it.
var errOtherProxy = &xianyu.Error{Kind: xianyu.KindUsage,
	Msg:     "the saved login uses another proxy than this command, so nothing was sent. Run it with the same XIANYU_PROXY or config proxy, or run `xianyu auth refresh` to move the saved login to this one",
	Suggest: []string{"xianyu config get proxy", "xianyu auth refresh"}}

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
	if t := retryAt(apiErr); !t.IsZero() {
		until = " until " + t.Local().Format("2006-01-02 15:04 MST")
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
		e.Suggest = []string{"xianyu auth status --check"}
	case apiErr.Code == "protocol_error":
		e.Kind = xianyu.KindAPIChanged
		e.Msg = fmt.Sprintf("the session engine returned HTTP %d (protocol_error): goofish answered the token renewal in an unexpected way", apiErr.Status)
		e.Suggest = []string{"xianyu auth status --check"}
	case apiErr.Status == http.StatusNotFound:
		e.Kind = xianyu.KindGeneric
		e.Msg = "the session engine returned HTTP 404 (" + apiErr.Code + "): the requested session, provider or endpoint was not found"
		e.Suggest = []string{"xianyu auth status --check"}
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
		e.Msg = "this version of the cli cannot use the saved session. Check it with `xianyu auth status --check`"
	case apiErr.Code == "upstream_request_failed":
		e.Msg = "the request reached goofish, or may have, but no answer came back. It was not retried, because it may have taken effect; check before running it again"
	case apiErr.Code == "body_too_large" || apiErr.Code == "response_too_large":
		e.Kind = xianyu.KindGeneric
		e.Msg = "the request or goofish's answer exceeds the session engine's size limit"
	case apiErr.Status == http.StatusUnauthorized || apiErr.Status == http.StatusForbidden:
		e.Kind = xianyu.KindAuth
		e.Reason = "engine_access"
		e.Msg = "the session engine rejected local access; check that its files belong to you"
	case apiErr.Status < 500:
		e.Kind = xianyu.KindGeneric
		e.Msg = "the session engine rejected the request (" + apiErr.Code + ")"
	default:
		e.Msg = "the session engine could not complete the operation (" + apiErr.Code + "); it may already have completed. Check `xianyu auth status --check` before retrying"
	}
	return e
}

// newSessionID names one login's engine session: namespaced by the program,
// because other programs keep sessions there too, and by credentials file and
// profile, so separate CLI homes never collide, plus a random part, so a new
// login never overwrites the session it replaces.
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

// galletonProgram is the installed session engine, which every program of the
// user shares.
func galletonProgram() string {
	dir, err := galleton.DefaultDir()
	if err != nil {
		return ""
	}
	name := "galleton"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, "bin", name)
}

func galletonInstalled() bool {
	_, err := os.Stat(galletonProgram())
	return err == nil
}

// galletonPresent reports whether this machine can hold a saved login. If it
// cannot, commands other than a login must not download the engine to find out.
func (a *App) galletonPresent() bool { return galletonInstalled() || a.privateVault() != "" }

// openGalleton starts the shared session engine if needed, installing it on
// first use, and registers the given providers.
func openGalleton(ctx context.Context, replace bool, providers ...galleton.ProviderConfig) (*galleton.Client, error) {
	var release galleton.Release
	if err := json.Unmarshal(galletonRelease, &release); err != nil {
		return nil, err
	}
	return galleton.Open(ctx, galleton.Options{Release: release, Providers: providers, Replace: replace})
}

// galletonClient is this invocation's connection to the session engine, with
// the goofish provider registered. replace moves saved logins to this
// invocation's proxy; without it a different proxy is an error, so a login never
// leaves through an address the user did not choose for it.
func (a *App) galletonClient(ctx context.Context, replace bool) (*galleton.Client, error) {
	if a.sessionClient != nil {
		return a.sessionClient, nil
	}
	if a.Proxy.Err != nil {
		return nil, a.Proxy.Err
	}
	// Only a broken engine setting stops the engine. A config.toml that cannot
	// be read leaves the proxy and interval at their defaults, which the login
	// path tolerates so the file can be repaired afterwards.
	if err := a.Gate.Err(); err != nil && a.cfgErr == nil {
		return nil, err
	}
	proxy := ""
	if a.Proxy.URL != nil {
		proxy = a.Proxy.URL.String()
	}
	provider, err := xianyu.Adapter(proxy, a.Gate.Interval(), throttle.Cooldown)
	if err != nil {
		return nil, err
	}
	vault, certain := a.privateVault(), true
	if vault != "" && !replace {
		// The engine compares the proxy of the logins it has, not of new ones.
		var same bool
		if same, certain = samePrivateProxy(vault, proxy); !same {
			return nil, errOtherProxy
		}
	}
	c, err := openGalleton(ctx, replace, provider)
	var conflict *galleton.Error
	if errors.As(err, &conflict) && conflict.Code == "provider_conflict" {
		return nil, errOtherProxy
	} else if err != nil {
		return nil, err
	}
	// The engine keeps a pause of its own across restarts. This covers one that
	// could not be set, and a cooldown longer than the engine's 24 hours. It comes
	// before the adoption, which brings sessions the engine may renew at once.
	if err := a.pauseForCooldown(ctx, c); err != nil {
		return nil, err
	}
	a.sessionClient = c
	if vault != "" && a.adoptPrivateVault(ctx, c, vault) == nil && !certain {
		fmt.Fprintln(a.Stderr, "xianyu: the previous version did not record which proxy the saved login used. From now on it uses the proxy of this command")
	}
	if err := a.recordEngineBlocks(ctx, c); err != nil {
		return nil, err
	}
	// Whatever is left stays queued, and must not stop the command.
	_ = a.deleteQueued(ctx, c)
	return c, nil
}

// galletonIfPresent is the engine for work that needs no login of this profile:
// a pause or a deletion. It returns nil when the engine is not installed, and
// registers nothing, so it also works when this command uses another proxy.
func (a *App) galletonIfPresent(ctx context.Context) (*galleton.Client, error) {
	if a.sessionClient != nil {
		return a.sessionClient, nil
	}
	if a.privateVault() != "" {
		if c, err := a.galletonClient(ctx, false); err != errOtherProxy {
			return c, err
		}
	}
	if !galletonInstalled() {
		return nil, nil
	}
	return openGalleton(ctx, false)
}

// pauseForCooldown holds the engine's own renewals for the rest of a running
// cooldown. It holds the state lock meanwhile, so a pause and `cooldown clear`
// cannot overtake each other. It never lifts a pause: another process may have
// just recorded a block.
func (a *App) pauseForCooldown(ctx context.Context, c *galleton.Client) error {
	if until, err := a.Gate.Cooldown(); err != nil || until.IsZero() {
		return err
	}
	return a.Gate.HoldCooldown(ctx, func(left time.Duration) error {
		if left <= 0 {
			return nil
		}
		seconds := min(int(left/time.Second)+1, 86400) // the engine's limit
		_, err := c.Pause(ctx, xianyu.Provider, seconds)
		if err == nil || isNotFound(err) { // no goofish login was ever saved
			return nil
		}
		return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", a.Client.Host(), managedError(err))
	})
}

// resumeAfterClear lifts the engine's pause after `cooldown clear`, unless
// another process was blocked in between.
func (a *App) resumeAfterClear(ctx context.Context) error {
	c, err := a.galletonIfPresent(ctx)
	if err != nil || c == nil {
		return err
	}
	return a.Gate.HoldCooldown(ctx, func(left time.Duration) error {
		if left > 0 {
			return nil
		}
		_, err := c.Resume(ctx, xianyu.Provider)
		if err == nil || isNotFound(err) {
			return nil
		}
		return managedError(err)
	})
}

// recordEngineBlocks starts the shared cooldown when goofish blocked a renewal
// the engine only pauses its own calls.
// the engine only backs off the one session.
func (a *App) recordEngineBlocks(ctx context.Context, c *galleton.Client) error {
	sessions, err := c.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Provider != xianyu.Provider || s.Status != "retry_wait" || s.Error == nil || s.Error.Code != "upstream_blocked" {
			continue
		}
		if _, err := a.Gate.EngineBlock("goofish's anti-bot system blocked the session engine's scheduled token renewal", s.NextRefresh); err != nil {
			return err
		}
	}
	return nil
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

// deleteQueued deletes every logged-out or replaced session through c, or
// through a client it opens when c is nil, and acknowledges the ones that are
// gone. It returns nil when nothing queued is left, and an error when some
// could not be deleted (they stay queued and are retried on the next attach).
func (a *App) deleteQueued(ctx context.Context, c *galleton.Client) error {
	queued := slices.Clone(a.Creds.Forget)
	for _, s := range a.Creds.Profiles {
		queued = append(queued, s.Replaced...)
	}
	if len(queued) == 0 {
		return nil
	}
	if c == nil {
		var err error
		if c, err = a.galletonIfPresent(ctx); err != nil {
			return fmt.Errorf("the profile is logged out here, but its session could not be deleted from this machine yet. Run `xianyu auth logout` again: %w", managedError(err))
		}
	}
	var deleted, absent []string
	for _, id := range queued {
		err := error(nil)
		if c != nil {
			err = c.Forget(ctx, id)
		}
		switch {
		case c == nil || isNotFound(err): // gone with the engine, or never moved to it
			absent = append(absent, id)
		case err != nil:
			fmt.Fprintf(a.Stderr, "xianyu: could not remove the logged-out session %s from the engine yet (it is retried later): %v\n", id, managedError(err))
		default:
			deleted = append(deleted, id)
		}
	}
	var kept error
	if dir := a.privateVault(); dir != "" && len(absent) > 0 {
		kept = a.discardVault(ctx, c, dir)
	}
	if kept == nil {
		deleted = append(deleted, absent...)
	}
	return errors.Join(kept, a.acknowledge(ctx, deleted))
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

// hasOtherProfile reports whether another profile is logged in. All logins share
// one proxy, and a login of this profile does not speak for the others.
func (a *App) hasOtherProfile() bool {
	for name := range a.Creds.Profiles {
		if name != a.Profile {
			return true
		}
	}
	return false
}

// importSession imports a cookie set into the engine under a new session ID,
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
	// Before the first login installs anything.
	if err := a.admit(ctx); err != nil {
		return err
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
	// A login states which proxy the account uses from now on.
	c, err := a.galletonClient(ctx, !a.hasOtherProfile())
	if err != nil {
		return managedError(err)
	}
	in := galleton.Credentials{Provider: xianyu.Provider, CookieOrigin: xianyu.Origins[0], Cookies: cookies}
	// The engine renews an imported session right away. That renewal is a
	// request to goofish like any other, so it waits for the gate.
	if err := a.Gate.Wait(ctx); err != nil {
		return err
	}
	forget := func(id string) {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := c.Forget(cleanup, id); err != nil && !isNotFound(err) {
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
	if err := a.deleteQueued(ctx, c); err != nil {
		fmt.Fprintf(a.Stderr, "xianyu: the login is saved, but the one it replaces is left: %v\n", err)
	}
	return nil
}
