package xianyu

import (
	"encoding/json"
	"time"
)

// The account's cookies live in the Galleton session engine, not in the CLI.
// The engine attaches them to every request and keeps whatever the gateway
// sets; `_m_h5_tk` rotates constantly and cookie2 must never be replaced by
// the guest value the renewal endpoint answers with.

// Provider names the session engine's provider. Goofish has one site, so one
// provider, whatever base a test points the client at.
const Provider = "goofish"

// RefreshInterval is how often the engine calls the guest feed endpoint to
// rotate `_m_h5_tk`. The cookie carries Max-Age=5400 but the ecosystem treats
// it as ten-minute-lived; five minutes is comfortably inside either.
const RefreshInterval = 300

// ProtectedCookies are the cookies no renewal may replace. The very endpoint
// used for renewal (the guest home feed) answers with `cookie2=…; Max-Age=-1`;
// without this list the engine would delete the real session on its first
// rotation. It is the one field that looks optional and destroys logins.
var ProtectedCookies = []string{"cookie2", "unb", "sgcookie", "_tb_token_"}

// MaxRequestBody bounds one managed request; mtop bodies are a few KiB.
const MaxRequestBody = 1 << 20

// AdapterProxyEnv is the environment variable the adapter's proxy_env names.
// The engine reads the URL from it, so the variable name is all that is
// written to adapters.json.
const AdapterProxyEnv = "XIANYU_GALLETON_PROXY"

type adapterResponse struct {
	ExpiresInPointer string `json:"expires_in_pointer,omitempty"`
	RequireSetCookie bool   `json:"require_set_cookie,omitempty"`
}

type blockSignature struct {
	Status         []int  `json:"status"`
	BodyContains   string `json:"body_contains,omitempty"`
	Header         string `json:"header,omitempty"`
	HeaderContains string `json:"header_contains,omitempty"`
	NotJSON        bool   `json:"not_json,omitempty"`
}

type adapterProvider struct {
	Name                   string            `json:"name"`
	Kind                   string            `json:"kind"`
	Origins                []string          `json:"origins"`
	RefreshURL             string            `json:"refresh_url"`
	RefreshMethod          string            `json:"refresh_method"`
	RefreshHeaders         map[string]string `json:"refresh_headers"`
	BodyFormat             string            `json:"body_format"`
	Body                   map[string]string `json:"body,omitempty"`
	Response               adapterResponse   `json:"response,omitempty"`
	RefreshIntervalSeconds int               `json:"refresh_interval_seconds"`
	RefreshBeforeSeconds   int               `json:"refresh_before_seconds"`
	CookieDomain           string            `json:"cookie_domain"`
	ProtectedCookies       []string          `json:"protected_cookies"`
	BlockSignatures        []blockSignature  `json:"block_signatures,omitempty"`
	MinIntervalMS          int               `json:"min_interval_ms"`
	KeepAlive              bool              `json:"keep_alive"`
	MaxRequestBodyBytes    int               `json:"max_request_body_bytes"`
	MaxResponseBodyBytes   int               `json:"max_response_body_bytes"`
	ProxyEnv               string            `json:"proxy_env,omitempty"`
}

// Adapter renders the session engine's configuration: one goofish provider
// whose renewal is the guest-safe home feed call. withProxy makes the engine
// route every renewal and account request through AdapterProxyEnv and never
// directly; the environment holds the URL, so a proxy with credentials can
// never land in the adapter file. interval is the CLI's request gap, which the
// engine keeps between its own calls too.
func Adapter(withProxy bool, interval time.Duration) ([]byte, error) {
	p := adapterProvider{
		Name:    Provider,
		Kind:    "http",
		Origins: Origins,
		RefreshURL: "https://h5api.m.goofish.com/h5/" + EPHomeFeed.API + "/1.0/?" +
			"jsv=2.7.2&appKey=" + AppKey + "&t=<MS>&sign=&v=1.0&type=originaljson&dataType=json" +
			"&timeout=20000&api=" + EPHomeFeed.API + "&sessionOption=AutoLoginOnly&spm_cnt=a21ybx.home.0.0",
		RefreshMethod: "POST",
		// No User-Agent on purpose. Goofish answers a browser identity with
		// `mtop_partitioned_detect=1; Partitioned`, which Galleton 0.1.x
		// rejects as an invalid rotation and then treats as a terminal
		// protocol_error, killing the session. A default Go identity gets the
		// same answer without that cookie, and the research found the user
		// agent does not move the RGV587 verdict either way (IP reputation
		// dominates), so nothing is lost by leaving it out.
		RefreshHeaders: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Accept":       "application/json",
			"Origin":       Origins[0],
			"Referer":      Origins[0] + "/",
		},
		BodyFormat: "form",
		Body:       map[string]string{"data": "{}"},
		// No response block: require_set_cookie cannot be satisfied here. A
		// goofish renewal only rotates `_m_h5_tk`/`_m_h5_tk_enc` and answers
		// `cookie2=…; Max-Age=-1`, so demanding every protected cookie be
		// replaced fails as protocol_error on every renewal.
		RefreshIntervalSeconds: RefreshInterval,
		RefreshBeforeSeconds:   60,
		CookieDomain:           ".goofish.com",
		ProtectedCookies:       ProtectedCookies,
		// A baxia wall is an HTML page, whatever its status; the engine counts
		// it as a block with a backoff, not a dead login.
		BlockSignatures: []blockSignature{
			{Status: []int{200, 403, 418, 429}, BodyContains: "baxia"},
			{Status: []int{200, 403, 418, 429}, BodyContains: "x5sec"},
			{Status: []int{403}, NotJSON: true},
		},
		MinIntervalMS:        int(interval / time.Millisecond),
		KeepAlive:            true,
		MaxRequestBodyBytes:  MaxRequestBody,
		MaxResponseBodyBytes: maxResponseBody,
	}
	if withProxy {
		p.ProxyEnv = AdapterProxyEnv
	}
	return json.MarshalIndent(map[string]any{"providers": []adapterProvider{p}}, "", "  ")
}
