package xianyu

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestAdapterShape pins the fields that are easy to get wrong and silent when
// they are: ordinary replies must not replace protected cookies, a
// require_set_cookie makes every renewal a protocol error, and a browser User
// Agent makes Goofish set a Partitioned cookie that Galleton 0.1.x fails on.
func TestAdapterShape(t *testing.T) {
	raw, err := Adapter(false, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Providers []struct {
			Name             string            `json:"name"`
			Kind             string            `json:"kind"`
			Origins          []string          `json:"origins"`
			RefreshURL       string            `json:"refresh_url"`
			RefreshHeaders   map[string]string `json:"refresh_headers"`
			BodyFormat       string            `json:"body_format"`
			Body             map[string]string `json:"body"`
			Response         map[string]any    `json:"response"`
			CookieDomain     string            `json:"cookie_domain"`
			BlockSignatures  []blockSignature  `json:"block_signatures"`
			ProtectedCookies []string          `json:"protected_cookies"`
			MinIntervalMS    int               `json:"min_interval_ms"`
			KeepAlive        bool              `json:"keep_alive"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(doc.Providers))
	}
	p := doc.Providers[0]
	if p.Name != "goofish" || p.Kind != "http" {
		t.Errorf("provider = %s/%s", p.Name, p.Kind)
	}
	if p.CookieDomain != ".goofish.com" {
		t.Errorf("cookie_domain = %q", p.CookieDomain)
	}
	for _, want := range []string{"cookie2", "unb", "sgcookie", "_tb_token_"} {
		found := false
		for _, c := range p.ProtectedCookies {
			found = found || c == want
		}
		if !found {
			t.Errorf("%s must be protected: ordinary replies could otherwise overwrite it", want)
		}
	}
	for _, code := range []string{"RGV587_ERROR", "FAIL_SYS_USER_VALIDATE", "FAIL_SYS_ILLEGAL_ACCESS", "FAIL_SYS_TRAFFIC_LIMIT"} {
		if !slices.ContainsFunc(p.BlockSignatures, func(sig blockSignature) bool {
			return sig.BodyContains == code && slices.Contains(sig.Status, 200) && slices.Contains(sig.Status, 403)
		}) {
			t.Errorf("renewal must stop on %s", code)
		}
	}
	if len(p.Response) != 0 {
		t.Errorf("response must be absent: require_set_cookie fails every goofish renewal, got %v", p.Response)
	}
	if _, ok := p.RefreshHeaders["User-Agent"]; ok {
		t.Error("the adapter must not send a browser User-Agent: goofish then sets a Partitioned cookie Galleton rejects")
	}
	if p.BodyFormat != "form" || p.Body["data"] != "{}" {
		t.Errorf("body = %s %v", p.BodyFormat, p.Body)
	}
	if !strings.Contains(p.RefreshURL, EPHomeFeed.API) || !strings.Contains(p.RefreshURL, "appKey="+AppKey) {
		t.Errorf("refresh_url = %s", p.RefreshURL)
	}
	if p.MinIntervalMS != 2000 {
		t.Errorf("min_interval_ms = %d", p.MinIntervalMS)
	}
	if !p.KeepAlive {
		t.Error("keep_alive should be on")
	}
	for _, o := range []string{"https://www.goofish.com", "https://h5api.m.goofish.com", "https://passport.goofish.com"} {
		found := false
		for _, got := range p.Origins {
			found = found || got == o
		}
		if !found {
			t.Errorf("origin %s missing", o)
		}
	}
}

func TestAdapterProxyEnv(t *testing.T) {
	raw, err := Adapter(true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"proxy_env": "`+AdapterProxyEnv+`"`) {
		t.Errorf("proxy_env missing from %s", raw)
	}
	// A direct connection writes no proxy_env at all, so the engine does not
	// demand a variable nobody set.
	raw, err = Adapter(false, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "proxy_env") {
		t.Errorf("proxy_env written for a direct connection: %s", raw)
	}
}

// TestAdapterNeverHoldsTheProxyURL pins finding 1: the adapter used to be
// handed the whole proxy URL, so an authenticated proxy wrote its credentials
// into adapters.json and then failed because the engine read the field as an
// environment variable name. Only the variable name may be written.
func TestAdapterNeverHoldsTheProxyURL(t *testing.T) {
	const secret = "s3cr3t-proxy-password"
	p := ResolveProxy("http://user:"+secret+"@127.0.0.1:8080", "")
	if p.Err != nil {
		t.Fatal(p.Err)
	}
	raw, err := Adapter(p.URL != nil, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{secret, "127.0.0.1:8080", "user:"} {
		if strings.Contains(string(raw), want) {
			t.Errorf("adapter holds %q: %s", want, raw)
		}
	}
	if !strings.Contains(string(raw), AdapterProxyEnv) {
		t.Errorf("adapter does not name the proxy variable: %s", raw)
	}
	if strings.Contains(p.Label, secret) {
		t.Errorf("the safe label holds the password: %s", p.Label)
	}
}
