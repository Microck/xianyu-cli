package xianyu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// maxResponseBody bounds one mtop response; a search page with 30 items is
// well under 2 MiB.
const maxResponseBody = 8 << 20

// DefaultBase is Goofish's mtop gateway. Sessions are per host, and Goofish
// has exactly one.
const DefaultBase = "https://h5api.m.goofish.com"

// Account is the logged-in session. Its cookies stay out of this process:
// the CLI implements Account with the Galleton session engine, which attaches
// them to every request and keeps whatever the gateway sets in return.
type Account interface {
	// Send performs one request with the session's cookies attached, never
	// retried. Failures are *Error.
	Send(ctx context.Context, method, rawURL string, header http.Header, body []byte) (status int, respHeader http.Header, respBody []byte, err error)
	// CookieHeader is the `Cookie:` value for the mtop origin, so the signer
	// can read `_m_h5_tk`. It reflects whatever the last request set.
	CookieHeader(ctx context.Context) (string, error)
	// Renew rotates the session's mtop token. Requests renew on their own;
	// this is for `xianyu auth refresh`.
	Renew(ctx context.Context) error
	// UserID is the account's unb, recorded at login.
	UserID() string
}

type Client struct {
	// Base is the mtop gateway (https://h5api.m.goofish.com). Tests point it
	// at a fake server.
	Base string
	// Debug, when non-nil, receives one line per request and response with
	// secrets redacted.
	Debug io.Writer
	// Account sends every mtop call.
	Account Account
	// Gate guards every request (cooldown, pacing, budget); see Gate.
	Gate Gate

	redactor *redactor
}

// New builds a client with the base URL from XIANYU_BASE_URL (tests point it
// at a fake server). It sends no CLI version: the gateway only answers the
// browser identity, and the site's risk control looks at the user agent.
func New() *Client {
	return &Client{Base: envOr("XIANYU_BASE_URL", DefaultBase)}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return strings.TrimRight(v, "/")
	}
	return def
}

// request is one mtop call as the transport sees it.
type request struct {
	endpoint Endpoint
	// data is the exact JSON string placed in the `data` form field and the
	// exact string the signature covers.
	data string
}

type response struct {
	status int
	header http.Header
	raw    []byte
}

// ret is Goofish's reply code, e.g. "SUCCESS::调用成功" or
// "RGV587_ERROR::SM::哎哟喂...". Code is the part before the first "::".
type envelope struct {
	Ret     []string        `json:"ret"`
	Data    json.RawMessage `json:"data"`
	Message string          `json:"message"`
}

func (e envelope) code() string {
	if len(e.Ret) == 0 {
		return ""
	}
	code, _, _ := strings.Cut(e.Ret[0], "::")
	return code
}

func (e envelope) retText() string {
	if len(e.Ret) == 0 {
		return ""
	}
	return e.Ret[0]
}

// call runs one mtop request and decodes its data into out (may be nil). It
// signs with the session's current token, retries a token error exactly once
// after the gateway rotates the cookie, and classifies every other failure.
func (c *Client) call(ctx context.Context, r request, out any) error {
	if c.Account == nil {
		return &Error{Kind: KindAuth, Msg: "this command needs a logged-in profile. Run `xianyu auth login`"}
	}
	endpoint := "POST " + r.endpoint.String()
	cookie, err := c.Account.CookieHeader(ctx)
	if err != nil {
		return err
	}
	env, err := c.attempt(ctx, r, cookie)
	if err != nil {
		return err
	}
	if code := env.code(); isTokenError(code) {
		// The gateway rejected the token and, in the same answer, set a fresh
		// `_m_h5_tk`. Re-read it and retry once: that is the whole bootstrap
		// for a session that has none yet, and a token refresh for one that
		// let its token expire. No gate wait here: attempt() gates every send,
		// so waiting again would charge this one retry three slots and three
		// request-budget units for two wire requests.
		c.debugf("! %s: %s; re-reading the session cookies", endpoint, env.retText())
		if cookie, err = c.Account.CookieHeader(ctx); err != nil {
			return err
		}
		if env, err = c.attempt(ctx, r, cookie); err != nil {
			return err
		}
	}
	if code := env.code(); code != "SUCCESS" {
		return c.retError(endpoint, env, r)
	}
	if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return &Error{Kind: KindAPIChanged, Endpoint: endpoint, Body: c.snippet(env.Data), Msg: "goofish returned a response the cli does not understand"}
		}
	}
	return nil
}

// attempt performs one signed call and parses the envelope. A non-JSON
// answer is the risk layer's HTML wall, which counts as a block.
func (c *Client) attempt(ctx context.Context, r request, cookie string) (envelope, error) {
	endpoint := "POST " + r.endpoint.String()
	t := nowMillis()
	token := TokenFromCookieHeader(cookie)
	params := url.Values{
		"jsv":           {"2.7.2"},
		"appKey":        {AppKey},
		"t":             {t},
		"sign":          {Sign(t, token, r.data)},
		"v":             {r.endpoint.Version},
		"type":          {"originaljson"},
		"accountSite":   {"xianyu"},
		"dataType":      {"json"},
		"timeout":       {"20000"},
		"api":           {r.endpoint.API},
		"sessionOption": {"AutoLoginOnly"},
	}
	if token == "" {
		// Bootstrap: the gateway rejects an unsigned call but hands out
		// `_m_h5_tk` in the same answer.
		params.Set("sign", "")
	}
	if r.endpoint.SPM != "" {
		params.Set("spm_cnt", r.endpoint.SPM)
	}
	u := c.Base + "/h5/" + r.endpoint.API + "/" + r.endpoint.Version + "/?" + params.Encode()
	// The body is encoded by hand: PostForm would double-encode the braces
	// and break the signature.
	body := []byte("data=" + url.QueryEscape(r.data))
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	header.Set("Accept", "application/json")
	header.Set("Origin", Origins[0])
	header.Set("Referer", Origins[0]+"/")
	// The browser User-Agent is deliberately not sent: it makes Goofish set a
	// `Partitioned` cookie that Galleton 0.1.x fails on (see adapter.go). The
	// risk control scores the IP and the session, not the agent string.
	header.Set("sec-fetch-site", "same-site")
	header.Set("sec-fetch-mode", "cors")
	header.Set("sec-fetch-dest", "empty")
	if err := c.wait(ctx); err != nil {
		return envelope{}, err
	}
	c.debugf("> POST %s (%d bytes of data)", r.endpoint, len(r.data))
	status, respHeader, raw, err := c.Account.Send(ctx, http.MethodPost, u, header, body)
	if err != nil {
		return envelope{}, err
	}
	c.debugf("< %d %s (%d bytes)", status, r.endpoint, len(raw))
	resp := response{status: status, header: respHeader, raw: raw}
	if isBlock(resp) {
		return envelope{}, c.blocked(ctx, endpoint, resp)
	}
	if status < 200 || status >= 300 {
		return envelope{}, c.statusError(endpoint, resp)
	}
	var env envelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&env); err != nil {
		// An HTML body only counts as the baxia wall when it carries a
		// risk-control marker. Anything else is a proxy, captive portal or
		// error page that answered in the gateway's place: a transport
		// failure, reported as one, not a block and not an API change.
		if isHTML(raw) {
			if hasRiskMarker(raw) {
				return envelope{}, c.blocked(ctx, endpoint, resp)
			}
			return envelope{}, &Error{
				Kind:     KindNetwork,
				Status:   status,
				Endpoint: endpoint,
				Body:     c.snippet(raw),
				Msg:      "something answered HTTP " + fmt.Sprint(status) + " with an HTML page in place of goofish's json. Nothing was sent to goofish, so check the proxy and the network",
			}
		}
		return envelope{}, &Error{Kind: KindAPIChanged, Status: status, Endpoint: endpoint, Body: c.snippet(raw), Msg: "goofish returned a response the cli does not understand"}
	}
	if env.code() == "" {
		return envelope{}, &Error{Kind: KindAPIChanged, Status: status, Endpoint: endpoint, Body: c.snippet(raw), Msg: "goofish returned a response the cli does not understand"}
	}
	return env, nil
}

// wait is the gate, last thing before the wire.
func (c *Client) wait(ctx context.Context) error {
	if c.Gate == nil {
		return nil
	}
	return c.Gate.Wait(ctx)
}

// isTokenError reports the two replies that mean "sign with a newer token and
// try once more": the token is missing (bootstrap) or expired. Note the
// gateway's own spelling, EXOIRED.
func isTokenError(code string) bool {
	return code == "FAIL_SYS_TOKEN_EMPTY" || code == "FAIL_SYS_TOKEN_EXOIRED" || code == "FAIL_SYS_TOKEN_EXPIRED"
}

// retError maps a non-SUCCESS reply to an *Error. Token errors that survive
// the retry, session expiry and the risk layer each get their own kind, so the
// exit code and the advice match what the user can do about it.
func (c *Client) retError(endpoint string, env envelope, r request) error {
	code, text := env.code(), env.retText()
	e := &Error{Endpoint: endpoint, Ret: text, Body: c.snippet(env.Data)}
	switch {
	case isTokenError(code):
		e.Kind = KindAuth
		e.Msg = "goofish rejected the session's mtop token twice in a row. Run `xianyu auth refresh`, and if that fails `xianyu auth login` again"
		e.Suggest = []string{"xianyu auth refresh", "xianyu auth status --check"}
	case code == "FAIL_SYS_SESSION_EXPIRED":
		e.Kind = KindAuth
		e.Msg = "goofish rejected the stored session. Run `xianyu auth login` again"
		e.Suggest = []string{"xianyu auth status", "xianyu auth login"}
	case code == "RGV587_ERROR":
		c.recordCooldown(endpoint, "goofish's anti-bot system refused the request (RGV587)")
		e.Kind = KindBlocked
		e.Msg = "goofish's anti-bot system blocked the request (RGV587), which happens to datacenter IPs and to sessions that request too much. Stop running xianyu commands for a few hours and use a residential connection"
		e.Suggest = BlockAdvice(c.Base, 0)
	case code == "FAIL_SYS_USER_VALIDATE":
		c.recordCooldown(endpoint, "goofish asked for a slider verification (FAIL_SYS_USER_VALIDATE)")
		e.Kind = KindBlocked
		e.Msg = "goofish wants a verification (slider) before it answers this account. The cli never automates that: open www.goofish.com in your normal browser, clear the check there, then export the cookies again with `xianyu auth login`"
		e.Suggest = BlockAdvice(c.Base, 0)
	case code == "FAIL_SYS_ILLEGAL_ACCESS":
		c.recordCooldown(endpoint, "goofish's risk layer refused the signed request (FAIL_SYS_ILLEGAL_ACCESS)")
		e.Kind = KindBlocked
		e.Msg = "goofish's risk layer refused the signed request. Most often the session's `_m_h5_tk` was stale: run `xianyu auth refresh`; if it keeps happening, stop for a few hours"
		e.Suggest = []string{"xianyu auth refresh", "xianyu cooldown"}
	case code == "FAIL_SYS_TRAFFIC_LIMIT":
		c.recordCooldown(endpoint, "goofish rate-limited the account (FAIL_SYS_TRAFFIC_LIMIT)")
		e.Kind = KindBlocked
		e.Msg = "goofish rate-limited the account. Stop requesting for a while; the cli's own pacing is the floor, not a guarantee"
		e.Suggest = BlockAdvice(c.Base, 0)
	case code == "TIMEOUT":
		e.Kind = KindNetwork
		e.Retryable = true
		e.Msg = "goofish timed out. Try again in a moment"
	case strings.HasPrefix(code, "FAIL_BIZ_"):
		e.Kind = KindGeneric
		e.Msg = "goofish refused the request: " + text
		if env.Message != "" {
			e.Msg += " (" + env.Message + ")"
		}
	case code == "FAIL_SYS_PARAM_INVALID" || code == "UNEXCEPT_REQUEST":
		e.Kind = KindUsage
		e.Msg = "goofish rejected the request's parameters: " + text
	default:
		e.Kind = KindAPIChanged
		e.Msg = "unexpected reply from goofish: " + text
	}
	return e
}

// recordCooldown starts the shared cooldown after the risk layer refused a
// request in the answer body (not in the HTTP status). It is best effort: the
// block the caller sees must not depend on the state file being writable.
func (c *Client) recordCooldown(endpoint, cause string) {
	if c.Gate == nil {
		return
	}
	if _, err := c.Gate.Block(cause+" on "+endpoint, 0); err != nil {
		c.debugf("! could not record the cooldown: %v", err)
	}
}

// statusError classifies a non-2xx answer from the gateway itself.
func (c *Client) statusError(endpoint string, resp response) error {
	e := &Error{Status: resp.status, Endpoint: endpoint, Body: c.snippet(resp.raw)}
	switch {
	case resp.status == http.StatusTooManyRequests:
		e.Kind = KindBlocked
		e.Msg = "goofish rate-limited the request (HTTP 429)"
		e.Suggest = BlockAdvice(c.Base, 0)
	case resp.status == http.StatusNotFound || resp.status == http.StatusGone:
		e.Kind = KindNotFound
		e.Msg = "goofish has nothing at " + endpoint
	case resp.status == http.StatusUnauthorized || resp.status == http.StatusForbidden:
		e.Kind = KindAuth
		e.Msg = "goofish refused the session (HTTP " + fmt.Sprint(resp.status) + "). Run `xianyu auth login` again"
	case resp.status >= 500:
		e.Kind = KindNetwork
		e.Retryable = true
		e.Msg = fmt.Sprintf("goofish answered HTTP %d. Try again later", resp.status)
	default:
		e.Kind = KindAPIChanged
		e.Msg = fmt.Sprintf("unexpected HTTP %d from goofish", resp.status)
	}
	return e
}

// blocked turns a risk-layer answer into the error the user sees, after
// recording the cooldown that keeps every process away from the site.
func (c *Client) blocked(ctx context.Context, endpoint string, resp response) error {
	e := &Error{Kind: KindBlocked, Status: resp.status, Endpoint: endpoint, Body: c.snippet(resp.raw)}
	what := fmt.Sprintf("goofish's anti-bot system blocked the request (HTTP %d on %s)", resp.status, endpoint)
	if resp.status == http.StatusTooManyRequests {
		what = "goofish rate-limited the request (HTTP 429 on " + endpoint + ")"
	}
	if c.Gate == nil {
		e.Msg = what + ". Stop running xianyu commands for a few hours"
		e.Suggest = BlockAdvice(c.Base, 0)
		return e
	}
	wait, err := c.Gate.Block(what, retryAfter(resp.header, time.Now()))
	e.Msg = what + ". Stop running xianyu commands: the cli will not contact goofish for the next " + FormatWait(wait) + ", because every retry keeps the block going. " + BlockHint
	if err != nil {
		e.Msg += fmt.Sprintf(" (the cooldown could not be saved: %v)", err)
	}
	e.Suggest = BlockAdvice(c.Base, wait)
	return e
}

// BlockHint is the one-line advice appended to every block message.
const BlockHint = "If it keeps happening, open www.goofish.com in your normal browser, clear any slider, and export the cookies again with `xianyu auth login`"

// BlockAdvice is the next-steps list printed under every block and cooldown
// error. wait is the time left; zero when unknown.
func BlockAdvice(base string, wait time.Duration) []string {
	first := "stop running xianyu commands for a few hours"
	if wait > 0 {
		first = "stop running xianyu commands and wait " + FormatWait(wait)
	}
	return []string{
		first,
		"use a residential connection; datacenter IPs are blocked by default",
		"xianyu cooldown (shows when the pause ends)",
		"xianyu auth login (re-export cookies after clearing a slider)",
	}
}

// FormatWait renders a remaining wait to the minute ("5h41m", "12m", "<1m").
func FormatWait(d time.Duration) string {
	d = d.Round(time.Minute)
	if d < time.Minute {
		return "<1m"
	}
	return strings.TrimSuffix(d.String(), "0s")
}

// isBlock reports a risk-layer wall. HTTP 429 (rate limit) and 418 (aliyun's
// punish status) are blocks by status. An HTML body is a block only when it
// carries a real risk-control marker: a proxy error page, a captive portal or
// a plain HTML 404 carries none, and treating one as a block would start a
// three-hour cooldown and exit 5 for what is really a transport problem. A
// bare 403 is not enough either, because a revoked session is also a 403; the
// marker is what tells the two apart.
func isBlock(resp response) bool {
	switch resp.status {
	case http.StatusTooManyRequests, http.StatusTeapot:
		return true
	}
	if !isHTML(resp.raw) {
		return false
	}
	return hasRiskMarker(resp.raw)
}

// riskMarkers are strings only baxia and the goofish risk layer serve. A
// plain HTML page from an intercepting proxy carries none of them.
var riskMarkers = []string{"baxia", "punish", "x5sec", "captcha", "rgv587", "滑块"}

// hasRiskMarker reports whether an HTML body is the risk layer's wall.
func hasRiskMarker(raw []byte) bool {
	lower := bytes.ToLower(raw)
	for _, marker := range riskMarkers {
		if bytes.Contains(lower, []byte(marker)) {
			return true
		}
	}
	return false
}

func isHTML(raw []byte) bool {
	head := bytes.TrimSpace(raw)
	if len(head) > 512 {
		head = head[:512]
	}
	head = bytes.ToLower(head)
	return bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html"))
}

func retryAfter(h http.Header, now time.Time) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}

func (c *Client) snippet(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if isHTML(raw) {
		s = fmt.Sprintf("(html page, %d bytes)", len(raw))
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return c.redact(s)
}

func (c *Client) debugf(format string, args ...any) {
	if c.Debug != nil {
		fmt.Fprintf(c.Debug, format+"\n", args...)
	}
}
