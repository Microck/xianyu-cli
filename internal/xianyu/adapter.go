package xianyu

import (
	"encoding/json"
	"time"
)

// Provider names the session engine's provider. Goofish has one site, so one
// provider, whatever base a test points the client at.
const Provider = "goofish"

// RefreshInterval is how often the engine calls the guest feed endpoint to
// rotate `_m_h5_tk`. The cookie carries Max-Age=5400 but the ecosystem treats
// it as ten-minute-lived; five minutes is comfortably inside either.
const RefreshInterval = 300

// ProtectedCookies prevents ordinary replies from replacing login cookies.
// Successful renewals can still replace or delete them.
var ProtectedCookies = []string{"cookie2", "unb", "sgcookie", "_tb_token_"}

// MaxRequestBody bounds one managed request; mtop bodies are a few KiB.
const MaxRequestBody = 1 << 20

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
	BlockPauseSeconds      int               `json:"block_pause_seconds"`
	MinIntervalMS          int               `json:"min_interval_ms"`
	KeepAlive              bool              `json:"keep_alive"`
	MaxRequestBodyBytes    int               `json:"max_request_body_bytes"`
	MaxResponseBodyBytes   int               `json:"max_response_body_bytes"`
	Proxy                  string            `json:"proxy,omitempty"`
}

// Adapter is the goofish provider the CLI registers with the session engine.
// Its renewal is the guest-safe home feed call. proxy, when set, is the only
// route of every renewal and account request; it may hold credentials, because
// the engine stores the provider encrypted. interval is the CLI's request gap,
// which the engine keeps between its own calls too. cooldown is how long the
// engine stops for all sessions after a blocked renewal, also when no command
// runs that could tell it to.
//
// Saved sessions are bound to this definition. Changing anything but the proxy,
// the pacing, the size limits or the block settings logs every user out.
func Adapter(proxy string, interval, cooldown time.Duration) (json.RawMessage, error) {
	blockStatuses := []int{200, 403, 418, 429}
	p := adapterProvider{
		Name:    Provider,
		Kind:    "http",
		Origins: Origins,
		RefreshURL: "https://h5api.m.goofish.com/h5/" + EPHomeFeed.API + "/1.0/?" +
			"jsv=2.7.2&appKey=" + AppKey + "&t=<MS>&sign=&v=1.0&type=originaljson&dataType=json" +
			"&timeout=20000&api=" + EPHomeFeed.API + "&sessionOption=AutoLoginOnly&spm_cnt=a21ybx.home.0.0",
		RefreshMethod: "POST",
		// No User-Agent on purpose. Goofish answers a browser identity with
		// `mtop_partitioned_detect=1; Partitioned`, a kind of cookie the engine
		// does not support. A default Go identity gets the same answer without
		// that cookie, and the research found the user agent does not move the
		// RGV587 verdict either way (IP reputation dominates), so nothing is
		// lost by leaving it out.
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
		// A JSON Block can arrive with HTTP 200. Recognize it before the
		// engine accepts the response as a successful renewal.
		BlockSignatures: []blockSignature{
			{Status: blockStatuses, BodyContains: "RGV587_ERROR"},
			{Status: blockStatuses, BodyContains: "FAIL_SYS_USER_VALIDATE"},
			{Status: blockStatuses, BodyContains: "FAIL_SYS_ILLEGAL_ACCESS"},
			{Status: blockStatuses, BodyContains: "FAIL_SYS_TRAFFIC_LIMIT"},
			{Status: blockStatuses, BodyContains: "baxia"},
			{Status: blockStatuses, BodyContains: "x5sec"},
			{Status: []int{403}, NotJSON: true},
		},
		BlockPauseSeconds:    int(cooldown / time.Second),
		MinIntervalMS:        int(interval / time.Millisecond),
		KeepAlive:            true,
		MaxRequestBodyBytes:  MaxRequestBody,
		MaxResponseBodyBytes: maxResponseBody,
		Proxy:                proxy,
	}
	return json.Marshal(p)
}
