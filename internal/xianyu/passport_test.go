package xianyu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microck/galleton/cookiefile"
)

// fakePassport stands in for passport.goofish.com. It answers mini_login,
// generate, query and login_token, and follows a scripted poll sequence, the
// way the real service walks NEW → SCANED → CONFIRMED. The cookie round trip is
// the point of the stand-in: mini_login sets XSRF-TOKEN/cookie2/cna and the
// generate and poll handlers assert those values came back, which only works
// when the client's jar is attached.
type fakePassport struct {
	t        *testing.T
	frames   []fakePoll
	exchangs int32
	polls    int32
	// generates counts generate.do answers, so each code is distinct.
	generates int32
	srv       *httptest.Server
	// badGenerate answers generate.do with a body the CLI cannot read, to pin
	// what its diagnostics carry.
	badGenerate bool

	generateQuery url.Values
}

// fakePoll is one scripted query.do answer. Token and SetUnb are independent:
// the live server has sent CONFIRMED with a token, and CONFIRMED with only a
// session cookie.
type fakePoll struct {
	Status string
	Token  string
	// LgToken is used when Token is empty, the live server's fallback field.
	LgToken string
	// SetUnb makes this poll set the `unb` cookie itself.
	SetUnb string
}

func newFakePassport(t *testing.T, frames ...fakePoll) *fakePassport {
	t.Helper()
	f := &fakePassport{t: t, frames: frames}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mini_login.htm":
			http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "csrf-1", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "cookie2", Value: "guest-cookie2", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "cna", Value: "device-1", Path: "/"})
			_, _ = w.Write([]byte("<html>login</html>"))
		case "/newlogin/qrcode/generate.do":
			// The cookie the page set must come back on this request; the live
			// passport rejects a missing CSRF token.
			f.generateQuery = r.URL.Query()
			if f.badGenerate {
				_, _ = w.Write([]byte(`{"content":{"success":true,"data":{"token":"secret-token"}}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{
				"success": true,
				"data": map[string]any{
					"resultCode":  100,
					"t":           "1700000000000",
					"ck":          "ck-1",
					"codeContent": fmt.Sprintf("https://passport.goofish.com/qrcodeCheck.htm?lgToken=%d", atomic.AddInt32(&f.generates, 1)),
				},
			}})
		case "/newlogin/qrcode/query.do":
			i := int(atomic.AddInt32(&f.polls, 1)) - 1
			frame := fakePoll{Status: QRNew}
			if i < len(f.frames) {
				frame = f.frames[i]
			} else if len(f.frames) > 0 {
				// After the script runs out, repeat the last frame.
				frame = f.frames[len(f.frames)-1]
			}
			if err := r.ParseForm(); err != nil {
				f.t.Errorf("poll form: %v", err)
			}
			if got := r.Form.Get("t"); got != "1700000000000" {
				f.t.Errorf("poll t = %q", got)
			}
			if got := r.Form.Get("deviceId"); got != "device-1" {
				f.t.Errorf("poll deviceId = %q, want the cna cookie the page set", got)
			}
			if got := r.Form.Get("_csrf_token"); got != "csrf-1" {
				f.t.Errorf("poll _csrf_token = %q, want the cookie the page set", got)
			}
			if frame.SetUnb != "" {
				http.SetCookie(w, &http.Cookie{Name: "unb", Value: frame.SetUnb, Path: "/"})
			}
			data := map[string]any{"qrCodeStatus": frame.Status}
			if frame.Status == QRConfirmed {
				if token := firstNonEmpty(frame.Token, frame.LgToken); token != "" {
					data["token"] = token
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{"success": true, "data": data}})
		case "/login_token/login.do":
			atomic.AddInt32(&f.exchangs, 1)
			http.SetCookie(w, &http.Cookie{Name: "unb", Value: "2200000000001", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "cookie2", Value: "real-session", Path: "/"})
			_, _ = w.Write([]byte(`{"content":{"success":true}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// client returns the passport client exactly as production builds it. Only the
// base URLs and the poll gap change, so a constructor that forgets to attach
// the cookie jar fails these tests instead of being papered over.
func (f *fakePassport) client() *Passport {
	p, _ := NewPassport(Proxy{})
	p.Base = f.srv.URL
	// RotateToken would otherwise reach h5api.m.goofish.com from a unit test.
	p.GatewayBase = f.srv.URL
	p.PollEvery = time.Millisecond
	return p
}

// exchanges is how many times the login_token exchange was called.
func (f *fakePassport) exchanges() int { return int(atomic.LoadInt32(&f.exchangs)) }

// polls is how many times the qr status was polled.
func (f *fakePassport) pollCount() int { return int(atomic.LoadInt32(&f.polls)) }

// TestPassportCollectsCookiesFromTheRealConstructor pins the bug that made QR
// login impossible: NewPassport built a cookie jar but never gave it to the
// HTTP client, so every Set-Cookie was dropped and generate.do went out with
// an empty CSRF token.
func TestPassportCollectsCookiesFromTheRealConstructor(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRNew})
	p, err := NewPassport(Proxy{})
	if err != nil {
		t.Fatal(err)
	}
	if p.HTTP.Jar == nil {
		t.Fatal("NewPassport's http.Client has no Jar: no Set-Cookie can ever be stored")
	}
	p.Base, p.PollEvery = f.srv.URL, time.Millisecond
	qr, err := p.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := p.cookie("XSRF-TOKEN"); got != "csrf-1" {
		t.Errorf("XSRF-TOKEN = %q, want the cookie mini_login set", got)
	}
	if got := p.cookie("cookie2"); got != "guest-cookie2" {
		t.Errorf("cookie2 = %q, want the cookie mini_login set", got)
	}
	// generate.do must carry what the page handed out, or the live passport
	// refuses the request.
	if got := f.generateQuery.Get("_csrf_token"); got != "csrf-1" {
		t.Errorf("generate _csrf_token = %q, want csrf-1", got)
	}
	if got := f.generateQuery.Get("hsiz"); got != "guest-cookie2" {
		t.Errorf("generate hsiz = %q, want guest-cookie2", got)
	}
	// The session cookie the exchange sets must land too.
	if err := p.Complete(context.Background(), "tok-x"); err != nil {
		t.Fatal(err)
	}
	if !p.HasSession() {
		t.Fatal("unb from login.do was not stored by the jar")
	}
	if got := p.cookie("cookie2"); got != "real-session" {
		t.Errorf("cookie2 after the exchange = %q, want the session value login.do set", got)
	}
	if qr.Content == "" {
		t.Error("no qr content")
	}
}

func TestPassportStart(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRNew})
	p := f.client()
	qr, err := p.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(qr.Content, "lgToken") {
		t.Errorf("qr content = %q", qr.Content)
	}
	if qr.T != "1700000000000" || qr.CK != "ck-1" {
		t.Errorf("qr handle = %+v", qr)
	}
	if p.DeviceID != "device-1" {
		t.Errorf("device id = %q, want the cna cookie", p.DeviceID)
	}
}

func TestPassportWaitConfirms(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRNew},
		fakePoll{Status: QRScanned},
		fakePoll{Status: QRConfirmed, Token: "tok-9"},
	)
	p := f.client()
	var notices []string
	p.Notice = func(s string) { notices = append(notices, s) }
	cookies, err := p.Login(context.Background(), 5*time.Second, discardQR)
	if err != nil {
		t.Fatal(err)
	}
	if !hasCookieName(cookies, "unb") {
		t.Fatalf("cookies do not hold unb: %+v", cookies)
	}
	if len(notices) < 2 {
		t.Errorf("expected progress notices for NEW and SCANNED, got %v", notices)
	}
}

// TestPassportShowsTheReplacementCode is the finding 4 bug: on expiry the
// flow generated a replacement internally and polled it while the CLI had
// already drawn the dead one, so nobody could scan the new code. Every code the
// flow polls must have been handed to the display callback.
func TestPassportShowsTheReplacementCode(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRExpired},
		fakePoll{Status: QRConfirmed, Token: "tok-1"},
	)
	p := f.client()
	var shown []string
	show := func(qr QR) error {
		if qr.Content == "" {
			t.Error("a code with no url was shown")
		}
		shown = append(shown, qr.Content)
		return nil
	}
	if _, err := p.Login(context.Background(), 5*time.Second, show); err != nil {
		t.Fatal(err)
	}
	if len(shown) != 2 {
		t.Fatalf("codes shown = %d (%v), want the first one and its replacement", len(shown), shown)
	}
	if shown[0] == shown[1] {
		t.Error("the replacement was not a new code")
	}
}

func TestPassportGivesUpAfterSecondExpiry(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRExpired},
		fakePoll{Status: QRExpired},
	)
	p := f.client()
	_, err := p.Login(context.Background(), 5*time.Second, discardQR)
	if err == nil {
		t.Fatal("expected an error after the second expiry")
	}
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
}

func TestPassportTimeout(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRNew})
	p := f.client()
	_, err := p.Login(context.Background(), 20*time.Millisecond, discardQR)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want a timeout", err)
	}
}

// TestPassportPollAfterDeadlineStops pins the other half of finding 4: the
// deadline used to be checked after the poll, so a flow could poll (and
// regenerate) after it had already timed out. With a zero timeout not one
// request may leave.
func TestPassportPollAfterDeadlineStops(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRNew})
	p := f.client()
	if _, err := p.Login(context.Background(), 0, discardQR); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if got := f.pollCount(); got != 0 {
		t.Errorf("polls = %d, want none after the deadline", got)
	}
}

// TestPassportCooldownRefusesTheLogin pins that a running cooldown stops the
// QR flow before it sends: the login is a goofish request like any other.
func TestPassportCooldownRefusesTheLogin(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRNew})
	p := f.client()
	g := &countingGate{refuse: &Error{Kind: KindBlocked, Msg: "cooling down"}}
	p.Gate = g
	_, err := p.Login(context.Background(), 5*time.Second, discardQR)
	if err == nil {
		t.Fatal("expected the cooldown to refuse the login")
	}
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindBlocked {
		t.Fatalf("err = %v, want KindBlocked", err)
	}
	if g.waits != 0 {
		t.Errorf("the gate was waited on %d times, want 0: the first check refuses", g.waits)
	}
}

// TestPassportErrorsCarryNoSecret pins the last part of finding 4: a passport
// error must name the endpoint and the answer's shape, never the URL's query
// (csrf token, exchange token) and never a raw body, because both are copied
// into the api-change issue link.
func TestPassportErrorsCarryNoSecret(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRNew})
	f.badGenerate = true
	p := f.client()
	_, err := p.Login(context.Background(), 5*time.Second, discardQR)
	if err == nil {
		t.Fatal("expected an error for the unreadable generate answer")
	}
	var xe *Error
	if !errors.As(err, &xe) {
		t.Fatalf("err = %v, want *Error", err)
	}
	secrets := []string{"csrf-1", "guest-cookie2", "lgToken", "secret"}
	for _, secret := range secrets {
		for _, field := range []string{xe.Msg, xe.Endpoint, xe.Body} {
			if strings.Contains(field, secret) {
				t.Errorf("error carries %q: %q", secret, field)
			}
		}
	}
	if !strings.Contains(xe.Endpoint, "generate") {
		t.Errorf("endpoint does not name the call: %q", xe.Endpoint)
	}
}

func TestPassportCompleteCollectsUnb(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRConfirmed, Token: "tok-2"})
	p := f.client()
	if p.HasSession() {
		t.Fatal("unb should not be set before the login")
	}
	if err := p.Complete(context.Background(), "tok-2"); err != nil {
		t.Fatal(err)
	}
	if !p.HasSession() {
		t.Fatal("unb should be set after the exchange")
	}
}

func TestPassportCookiesRequireUnb(t *testing.T) {
	p, _ := NewPassport(Proxy{})
	if _, err := p.cookies(); err == nil {
		t.Fatal("expected an error without unb")
	}
}

// discardQR is the display callback for tests that only care about the flow.
func discardQR(QR) error { return nil }

// hasCookieName reports whether an import candidate carries name with a value.
func hasCookieName(cookies []cookiefile.Cookie, name string) bool {
	for _, c := range cookies {
		if c.Name == name && c.Value != "" {
			return true
		}
	}
	return false
}

// login drives the same sequence auth login does: Login (page, generate, poll,
// exchange, rotate) and returns the client, because the fake is another origin.
func login(t *testing.T, f *fakePassport) (*Passport, error) {
	t.Helper()
	p := f.client()
	if _, err := p.Login(context.Background(), 5*time.Second, discardQR); err != nil {
		return nil, err
	}
	return p, nil
}

// TestPassportLoginExchangesTheToken is the ordinary path: the scan reaches
// CONFIRMED with a login token, and the exchange is what sets `unb`.
func TestPassportLoginExchangesTheToken(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRNew},
		fakePoll{Status: QRScanned},
		fakePoll{Status: QRConfirmed, Token: "tok-9"},
	)
	p, err := login(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.exchanges(); got != 1 {
		t.Fatalf("login_token exchanges = %d, want 1", got)
	}
	if got := p.cookie("unb"); got != "2200000000001" {
		t.Errorf("unb = %q, want the value the exchange set", got)
	}
}

// TestPassportLoginAcceptsScanState is the bug a live scan exposed: passport
// spells the middle state SCANED, with one N. A code that only knows SCANNED
// falls to the default branch and still logs in, so pin the accepted spelling.
func TestPassportLoginAcceptsScanState(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRScanned},
		fakePoll{Status: QRConfirmed, Token: "tok-1"},
	)
	p := f.client()
	var sawScanned bool
	p.Notice = func(s string) {
		if strings.Contains(s, "scanned; confirm") {
			sawScanned = true
		}
	}
	if _, err := p.Login(context.Background(), 5*time.Second, discardQR); err != nil {
		t.Fatal(err)
	}
	if !sawScanned {
		t.Errorf("status %q was not recognised as the scanned state", QRScanned)
	}
}

// TestPassportLoginWinsWithoutToken covers the second live failure: a CONFIRMED
// answer with no token that sets `unb` on the poll itself. The exchange must be
// skipped, not called with an empty token, and the session must still collect.
func TestPassportLoginWinsWithoutToken(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRNew},
		fakePoll{Status: QRConfirmed, SetUnb: "2200000000002"},
	)
	p, err := login(t, f)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.exchanges(); got != 0 {
		t.Fatalf("login_token exchanges = %d, want 0: the jar already held unb", got)
	}
	if got := p.cookie("unb"); got != "2200000000002" {
		t.Errorf("unb = %q, want the value the poll set", got)
	}
}

// TestPassportLoginNamesDataKeysWhenStuck covers the third case: CONFIRMED with
// neither a token nor a session cookie. The error must name the keys present in
// content.data, because that is the only evidence the next attempt has.
func TestPassportLoginNamesDataKeysWhenStuck(t *testing.T) {
	f := newFakePassport(t,
		fakePoll{Status: QRNew},
		fakePoll{Status: QRConfirmed},
	)
	_, err := login(t, f)
	if err == nil {
		t.Fatal("expected an error when CONFIRMED carries no token and no session")
	}
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAPIChanged {
		t.Fatalf("err = %v, want KindAPIChanged", err)
	}
	if !strings.Contains(xe.Msg, "qrCodeStatus") {
		t.Errorf("error does not name content.data's keys: %s", xe.Msg)
	}
	if f.exchanges() != 0 {
		t.Errorf("the exchange ran with no token")
	}
}

// TestPassportDebugNamesPollKeys pins the diagnostic: under --debug every
// non-NEW poll names the keys of content.data, and never their values.
func TestPassportDebugNamesPollKeys(t *testing.T) {
	f := newFakePassport(t, fakePoll{Status: QRConfirmed, Token: "secret-token-value"})
	p := f.client()
	var log strings.Builder
	p.Debug = &log
	if _, err := p.Login(context.Background(), 5*time.Second, discardQR); err != nil {
		t.Fatal(err)
	}
	out := log.String()
	if !strings.Contains(out, "content.data keys: qrCodeStatus, token") {
		t.Errorf("debug log does not name the poll's data keys:\n%s", out)
	}
	if strings.Contains(out, "secret-token-value") {
		t.Error("debug log leaked a token value")
	}
}
