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
// Agent makes Goofish set a Partitioned cookie the engine does not support.
func TestAdapterShape(t *testing.T) {
	raw, err := Adapter("", 2*time.Second, 3*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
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
		BlockPause       int               `json:"block_pause_seconds"`
		MinIntervalMS    int               `json:"min_interval_ms"`
		KeepAlive        bool              `json:"keep_alive"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Name != "goofish" || p.Kind != "http" {
		t.Errorf("provider = %s/%s", p.Name, p.Kind)
	}
	if p.BlockPause != 3*3600 {
		t.Errorf("block_pause_seconds = %d: the engine must stop after a block that no command saw", p.BlockPause)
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
		t.Error("the adapter must not send a browser User-Agent: goofish then sets a Partitioned cookie the engine does not support")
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

// TestAdapterProxy: the engine stores the provider encrypted, so the proxy goes
// in with its credentials. A direct connection names no proxy at all.
func TestAdapterProxy(t *testing.T) {
	const proxy = "http://user:secret@127.0.0.1:8080"
	raw, err := Adapter(proxy, time.Second, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"proxy":"`+proxy+`"`) {
		t.Errorf("proxy missing from %s", raw)
	}
	if raw, err = Adapter("", time.Second, time.Hour); err != nil || strings.Contains(string(raw), "proxy") {
		t.Errorf("a direct connection names a proxy: %s, %v", raw, err)
	}
}
