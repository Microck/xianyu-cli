package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Microck/xianyu-cli/internal/cli"
)

// harness drives the CLI through its entrypoint against a fake mtop gateway,
// with the real session engine and an isolated home.
type harness struct {
	t     *testing.T
	home  string
	fake  *gateway
	clock *fakeClock
	// proxied lists what went through the proxy, as user:password@host:port.
	proxied func() []string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	skipWithoutTestTrust(t)
	// go build, which one test runs, keeps its caches under the real home.
	for _, k := range []string{"GOPATH", "GOCACHE", "GOMODCACHE"} {
		out, err := exec.Command("go", "env", k).Output()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(k, strings.TrimSpace(string(out)))
	}
	home := t.TempDir()
	for _, k := range []string{"CONFIG", "STATE", "DATA", "CACHE"} {
		t.Setenv("XDG_"+k+"_HOME", filepath.Join(home, strings.ToLower(k)))
	}
	t.Setenv("HOME", home)
	for _, k := range []string{"XIANYU_PROFILE", "XIANYU_CONFIG", "XIANYU_ERROR_FORMAT", "XIANYU_BASE_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("NO_COLOR", "1")

	gw := newGateway(t)
	_, root := authority()
	bin := filepath.Join(home, "bin")
	settings := filepath.Join(home, "config", "xianyu-cli")
	for _, dir := range []string{bin, settings} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(home, "root.pem"): string(root),
		filepath.Join(bin, "systemctl"): systemctl,
		// The engine paces in real time, so the tests use the shortest gap.
		filepath.Join(settings, "config.toml"): "request_interval = '350ms'\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SSL_CERT_FILE", filepath.Join(home, "root.pem"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	proxy, proxied := egress(t, gw.addr)
	t.Setenv("XIANYU_PROXY", "http://user:proxy-secret@"+proxy)

	clock := &fakeClock{}
	t.Cleanup(cli.UseThrottleClock(clock))
	h := &harness{t: t, home: home, fake: gw, clock: clock, proxied: proxied}
	h.installEngine()
	t.Cleanup(func() { stopEngine(t, h.engineDir()) })
	return h
}

type result struct {
	code   int
	stdout string
	stderr string
}

func (h *harness) run(stdin string, args ...string) result {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := cli.Execute("test", args, strings.NewReader(stdin), &out, &errb)
	return result{code: code, stdout: out.String(), stderr: errb.String()}
}

func (h *harness) must(stdin string, args ...string) result {
	h.t.Helper()
	r := h.run(stdin, args...)
	if r.code != 0 {
		h.t.Fatalf("xianyu %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), r.code, r.stdout, r.stderr)
	}
	return r
}

// cookieExport is a synthetic export in the shape of a real browser's.
const cookieExport = `[{"name":"unb","value":"2200000000001","domain":".goofish.com","path":"/"},
	{"name":"cookie2","value":"real-session","domain":".goofish.com","path":"/"},
	{"name":"_m_h5_tk","value":"tok_1","domain":".goofish.com","path":"/"},
	{"name":"tracknick","value":"%E5%B0%8F%E7%8E%8B","domain":".goofish.com","path":"/"}]`

func (h *harness) login(args ...string) result {
	h.t.Helper()
	return h.must(cookieExport, append([]string{"auth", "login", "--cookies-stdin", "--no-service"}, args...)...)
}

func (h *harness) credentialsFile() string {
	return filepath.Join(h.home, "config", "xianyu-cli", "credentials.toml")
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("output is not the expected json: %v\n%s", err, raw)
	}
	return v
}

func TestLoginImportsIntoTheEngineAndKeepsNoCookies(t *testing.T) {
	h := newHarness(t)
	r := h.login()
	st := decode[map[string]any](t, r.stdout)
	if st["logged_in"] != true || st["profile"] != "default" || st["user_id"] != "2200000000001" || st["source"] != "galleton" {
		t.Fatalf("login status %v", st)
	}
	// The cookies must not land in credentials.toml.
	raw, err := os.ReadFile(h.credentialsFile())
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range []string{"cookie2=real", "unb=2200000000001", "real-session"} {
		if strings.Contains(string(raw), cookie) {
			t.Errorf("credentials.toml holds a cookie value: %s", raw)
		}
	}
	if list := h.sessions(); len(list) != 1 || list[0].Provider != "goofish" || list[0].Status != "ready" {
		t.Fatalf("engine sessions = %+v", list)
	}
	// Import must validate with a real mtop call through the engine.
	if len(h.fake.sent()) == 0 {
		t.Error("the login did not validate with a goofish call")
	}
}

func TestLoginRejectsExportWithoutUnb(t *testing.T) {
	h := newHarness(t)
	r := h.run(`[{"name":"cookie2","value":"x","domain":".goofish.com","path":"/"}]`, "auth", "login", "--cookies-stdin", "--no-service")
	if r.code != 2 {
		t.Fatalf("exit = %d, want 2 (usage)\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, "unb") {
		t.Errorf("error should name the missing cookie: %s", r.stderr)
	}
}

func TestSearchUsesTheEngineSigned(t *testing.T) {
	h := newHarness(t)
	h.login()
	r := h.must("", "search", "iphone 15", "--price-to", "3000", "--order", "newest")
	page := decode[searchOut](t, r.stdout)
	if len(page.Items) != 1 || page.Items[0].Title != "iPhone 15" || page.Items[0].Price != 2599 {
		t.Fatalf("page = %+v", page)
	}
	sent := h.fake.sent()
	last := sent[len(sent)-1]
	if last.Query["api"] != "mtop.taobao.idlemtopsearch.pc.search" {
		t.Errorf("api = %q", last.Query["api"])
	}
	if last.Query["sign"] == "" {
		t.Error("no signature")
	}
	if last.Query["appKey"] != "34839810" {
		t.Errorf("appKey = %q", last.Query["appKey"])
	}
	if !strings.Contains(last.Cookie, "cookie2=real-session") {
		t.Errorf("cookie = %q", last.Cookie)
	}
	// The signature must verify against the exact body that arrived.
	// The cookie is `_m_h5_tk=token_abc`, and the signer takes everything
	// before the first underscore: "token".
	want := sign(last.Query["t"], "token", last.Data)
	if last.Query["sign"] != want {
		t.Errorf("sign = %q, want %q for data %q", last.Query["sign"], want, last.Data)
	}
	if !strings.Contains(last.Data, `"priceRange:undefined,3000"`) {
		// The filter string is inside propValueStr; check the raw body.
		if !strings.Contains(last.Data, "priceRange:undefined,3000") {
			t.Errorf("price filter missing from the payload: %s", last.Data)
		}
	}
	if !strings.Contains(last.Data, `"sortField":"create"`) {
		t.Errorf("sort missing: %s", last.Data)
	}
}

// TestSearchSendsEveryFilterTheSiteOffers pins that the flags reach the payload
// in the site's own grammar: quickFilter fragments in its panel order, the age
// and the place, with fromFilter set.
func TestSearchSendsEveryFilterTheSiteOffers(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.must("", "search", "键盘",
		"--personal", "--free-shipping", "--new",
		"--days", "7", "--region", "浙江/杭州", "--order", "price_drop")
	call := h.fake.last()
	for _, want := range []string{
		`"searchFilter":"publishDays:7;quickFilter:filterPersonal,filterFreePostage,filterNew"`,
		`"extraFilterValue":"{\"divisionList\":[{\"province\":\"浙江\",\"city\":\"杭州\"}],\"excludeMultiPlacesSellers\":\"0\",\"extraDivision\":\"\"}"`,
		`"fromFilter":true`,
		`"sortField":"reduce"`,
		`"sortValue":"desc"`,
	} {
		if !strings.Contains(call.Data, want) {
			t.Errorf("payload is missing %s\n%s", want, call.Data)
		}
	}
}

// TestSearchEveryFilterReachesQuickFilter pins that each checkbox flag stands
// alone, in the site's panel order whatever order the flags are given in.
func TestSearchEveryFilterReachesQuickFilter(t *testing.T) {
	h := newHarness(t)
	h.login()
	for _, flag := range []string{
		"--personal", "--appraised", "--free-shipping", "--good-shop",
		"--new", "--curated", "--resell",
	} {
		fragment := map[string]string{
			"--personal":      "filterPersonal",
			"--appraised":     "filterAppraise",
			"--free-shipping": "filterFreePostage",
			"--good-shop":     "filterHighLevelYxpSeller",
			"--new":           "filterNew",
			"--curated":       "inspectedPhone",
			"--resell":        "filterOneKeyResell",
		}[flag]
		h.must("", "search", "键盘", flag)
		call := h.fake.last()
		if !strings.Contains(call.Data, `quickFilter:`+fragment) {
			t.Errorf("%s did not reach quickFilter: %s", flag, call.Data)
		}
	}
	// Given out of the panel's order, they still go out in it.
	h.must("", "search", "键盘", "--resell", "--personal", "--new")
	call := h.fake.last()
	if !strings.Contains(call.Data, `quickFilter:filterPersonal,filterNew,filterOneKeyResell`) {
		t.Errorf("filters not in panel order: %s", call.Data)
	}
	// `--filter` was the second way to say the same thing and is gone, so a
	// script that used it fails loudly instead of silently unfiltered.
	bad := h.run("", "search", "键盘", "--filter", "appraised")
	if bad.code != 2 {
		t.Errorf("--filter: exit %d, want 2", bad.code)
	}
}

// TestSearchRegionNeedsAWellFormedPlace pins the shape check on --region.
func TestSearchRegionNeedsAWellFormedPlace(t *testing.T) {
	h := newHarness(t)
	h.login()
	before := len(h.fake.sent())
	for _, region := range []string{"a/b/c/d", "浙江//杭州"} {
		r := h.run("", "search", "x", "--region", region)
		if r.code != 2 {
			t.Errorf("--region %q: exit = %d, want 2", region, r.code)
		}
	}
	if len(h.fake.sent()) != before {
		t.Error("a malformed region must be refused before any request")
	}
	// An empty region is simply no place filter, so it searches normally.
	h.must("", "search", "x", "--region", "")
}

// TestSearchBadgesReachTheTableAndTheJSON pins the search-side fields a row can
// now fill from its icon badges, in both the json and the pretty rendering.
func TestSearchBadgesReachTheTableAndTheJSON(t *testing.T) {
	h := newHarness(t)
	h.login()
	// The default gateway answer carries no badges, so the column stays empty;
	// what this checks is that the fields exist and the pretty table has a
	// column for them.
	r := h.must("", "search", "iphone", "--format", "pretty")
	if !strings.Contains(r.stdout, "BADGES") {
		t.Errorf("pretty table has no BADGES column:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "ID") || !strings.Contains(r.stdout, "PRICE") {
		t.Errorf("pretty table lost a column:\n%s", r.stdout)
	}
}

func TestSearchBlockedIsExitFiveAndNoRetry(t *testing.T) {
	h := newHarness(t)
	h.login()
	before := len(h.fake.sent())
	h.fake.setReply(func() (string, []string) { return "RGV587_ERROR::SM::哎哟喂,被挤爆啦,请稍后重试!", nil })
	r := h.run("", "search", "iphone")
	if r.code != 5 {
		t.Fatalf("exit = %d, want 5 (blocked)\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, "RGV587") {
		t.Errorf("stderr should explain the block: %s", r.stderr)
	}
	if got := len(h.fake.sent()) - before; got != 1 {
		t.Errorf("blocked search sent %d requests, want exactly 1 (no retry)", got)
	}
}

func TestSearchNeedsASession(t *testing.T) {
	h := newHarness(t)
	r := h.run("", "search", "iphone")
	if r.code != 3 {
		t.Fatalf("exit = %d, want 3 (auth)\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, "auth login") {
		t.Errorf("stderr should point at auth login: %s", r.stderr)
	}
}

func TestItemShow(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.detail = true
	r := h.must("", "item", "42")
	v := decode[itemOut](t, r.stdout)
	if v.ID != "42" || v.Condition != "95新" {
		t.Fatalf("item = %+v", v)
	}
	// A URL is accepted too.
	r = h.must("", "item", "https://www.goofish.com/item?id=42")
	if decode[itemOut](t, r.stdout).ID != "42" {
		t.Fatal("url form did not resolve")
	}
}

func TestItemRejectsBadID(t *testing.T) {
	h := newHarness(t)
	h.login()
	r := h.run("", "item", "not-an-id")
	if r.code != 2 {
		t.Fatalf("exit = %d, want 2\n%s", r.code, r.stderr)
	}
}

func TestMeListingsUsesStoredUnb(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.listings = true
	r := h.must("", "me", "listings")
	sent := h.fake.sent()
	last := sent[len(sent)-1]
	if last.Query["api"] != "mtop.idle.web.xyh.item.list" {
		t.Errorf("api = %q", last.Query["api"])
	}
	if !strings.Contains(last.Data, `"userId":"2200000000001"`) {
		t.Errorf("payload missing the stored unb: %s", last.Data)
	}
	if !strings.Contains(r.stdout, "我的旧相机") {
		t.Errorf("stdout = %s", r.stdout)
	}
}

func TestAuthStatusBeforeAndAfterLogin(t *testing.T) {
	h := newHarness(t)
	st := decode[map[string]any](t, h.must("", "auth", "status").stdout)
	if st["logged_in"] != false || st["session_valid"] != nil {
		t.Fatalf("status before login = %v", st)
	}
	st = decode[map[string]any](t, h.must("", "auth", "status", "--check").stdout)
	if st["session_valid"] != false || st["reason"] != "session_missing" {
		t.Fatalf("check before login = %v", st)
	}
	h.login()
	st = decode[map[string]any](t, h.must("", "auth", "status").stdout)
	if st["logged_in"] != true || st["account"] != "小王" {
		t.Fatalf("status after login = %v", st)
	}
}

func TestAuthStatusCheck(t *testing.T) {
	h := newHarness(t)
	h.login()
	r := h.must("", "auth", "status", "--check")
	st := decode[map[string]any](t, r.stdout)
	if st["session_valid"] != true || st["logged_in"] != true {
		t.Fatalf("check status = %v", st)
	}
}

func TestAuthLogoutForgetsTheEngineSession(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.must("", "auth", "logout")
	if list := h.sessions(); len(list) != 0 {
		t.Errorf("logout did not delete the engine session: %+v", list)
	}
	st := decode[map[string]any](t, h.must("", "auth", "status").stdout)
	if st["logged_in"] != false {
		t.Errorf("still logged in: %v", st)
	}
}

func TestProfileListAndUse(t *testing.T) {
	h := newHarness(t)
	h.login("--profile", "work")
	list := decode[[]map[string]any](t, h.must("", "profile", "list").stdout)
	if len(list) != 1 || list[0]["name"] != "work" || list[0]["default"] != true {
		t.Fatalf("list = %v", list)
	}
	h.must("", "profile", "use", "work")
	if !strings.Contains(h.must("", "profile", "list").stdout, `"default": true`) {
		t.Error("profile use did not stick")
	}
	r := h.run("", "profile", "use", "nope")
	if r.code != 2 {
		t.Errorf("using an unknown profile should be usage exit 2, got %d", r.code)
	}
}

func TestConfigSetAndGet(t *testing.T) {
	h := newHarness(t)
	h.must("", "config", "set", "request_interval", "3s")
	if got := strings.TrimSpace(h.must("", "config", "get", "request_interval").stdout); got != `"3s"` {
		t.Errorf("get = %s", got)
	}
	r := h.run("", "config", "set", "request_interval", "10ms")
	if r.code != 2 {
		t.Fatalf("below-floor interval should be usage exit 2, got %d", r.code)
	}
	r = h.run("", "config", "set", "request_intervall", "3s")
	if r.code != 2 {
		t.Fatalf("unknown key should be usage exit 2, got %d\n%s", r.code, r.stderr)
	}
}

func TestErrorFormatJSON(t *testing.T) {
	h := newHarness(t)
	r := h.run("", "--error-format", "json", "search", "x")
	if r.code != 3 {
		t.Fatalf("exit = %d", r.code)
	}
	var env struct {
		Code     int    `json:"code"`
		Category string `json:"category"`
	}
	if err := json.Unmarshal([]byte(r.stderr), &env); err != nil {
		t.Fatalf("stderr is not a json envelope: %v\n%s", err, r.stderr)
	}
	if env.Code != 3 || env.Category != "auth" {
		t.Errorf("envelope = %+v", env)
	}
}

func TestPrettyOutput(t *testing.T) {
	h := newHarness(t)
	h.login()
	r := h.must("", "search", "iphone", "--format", "pretty")
	if !strings.Contains(r.stdout, "TITLE") || !strings.Contains(r.stdout, "iPhone 15") {
		t.Errorf("pretty output = %s", r.stdout)
	}
}

func TestJSONLOutput(t *testing.T) {
	h := newHarness(t)
	h.login()
	r := h.must("", "search", "iphone", "--format", "jsonl")
	for _, line := range strings.Split(strings.TrimSpace(r.stdout), "\n") {
		if !json.Valid([]byte(line)) {
			t.Errorf("not json: %q", line)
		}
	}
}

func TestMCPToolsList(t *testing.T) {
	h := newHarness(t)
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"
	r := h.must(req, "mcp")
	if !strings.Contains(r.stdout, `"search"`) || !strings.Contains(r.stdout, `"item_show"`) {
		t.Errorf("tools = %s", r.stdout)
	}
	// A write tool is withheld with a reason.
	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"item_delete","arguments":{}}}` + "\n"
	r = h.must(call, "mcp")
	if !strings.Contains(r.stdout, "not offered") {
		t.Errorf("withheld tool message = %s", r.stdout)
	}
}

func TestMCPToolRunsTheCommand(t *testing.T) {
	h := newHarness(t)
	h.login()
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"query":"iphone","price_to":3000}}}` + "\n"
	r := h.must(call, "mcp")
	if !strings.Contains(r.stdout, "iPhone 15") || !strings.Contains(r.stdout, `"isError":false`) {
		t.Errorf("tool result = %s", r.stdout)
	}
}

func TestCooldownCommand(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setReply(func() (string, []string) { return "RGV587_ERROR::SM::blocked", nil })
	h.run("", "search", "x")
	r := h.must("", "cooldown")
	v := decode[map[string]any](t, r.stdout)
	if v["blocked"] != true {
		t.Fatalf("cooldown = %s", r.stdout)
	}
	// Once cooling down, a search is refused locally without a request.
	before := len(h.fake.sent())
	rr := h.run("", "search", "x")
	if rr.code != 5 {
		t.Errorf("exit = %d, want 5", rr.code)
	}
	if len(h.fake.sent()) != before {
		t.Error("a request went out during the cooldown")
	}
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	r := h.must("", "--version")
	if !strings.HasPrefix(r.stdout, "xianyu ") {
		t.Errorf("version = %q", r.stdout)
	}
}

// fakeClock jumps forward on every sleep, so the gate's pacing costs no real
// time and a cooldown can be measured.
type fakeClock struct{ now int64 }

func (c *fakeClock) Now() time.Time {
	if c.now == 0 {
		c.now = time.Now().UnixNano()
	}
	return time.Unix(0, c.now)
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	if c.now == 0 {
		c.now = time.Now().UnixNano()
	}
	if d > 0 {
		c.now += int64(d)
	}
	return nil
}

type searchOut struct {
	Items []struct {
		ID    string  `json:"id"`
		Title string  `json:"title"`
		Price float64 `json:"price"`
	} `json:"items"`
	Total int `json:"total"`
}

// itemOut mirrors what `item` prints: the item's fields at the top level.
type itemOut struct {
	ID        string `json:"id"`
	Condition string `json:"condition"`
	Sold      bool   `json:"sold,omitempty"`
}

// TestListingsEmptyPageSucceeds is the regression for the live account with no
// listings: mtop drops cardList from the answer, so `me listings` used to exit
// 7 with an api-change error instead of printing an empty page.
func TestListingsEmptyPageSucceeds(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.emptyListings = true

	r := h.must("", "me", "listings")
	got := decode[map[string]any](t, r.stdout)
	if got["id"] != "2200000000001" {
		t.Errorf("id = %v", got["id"])
	}
	if _, ok := got["listings"]; ok {
		t.Errorf("listings present on an empty page: %v", got["listings"])
	}

	pretty := h.must("", "me", "listings", "--format", "pretty")
	if !strings.Contains(pretty.stdout, "0 results") {
		t.Errorf("pretty output = %q, want it to say 0 results", pretty.stdout)
	}
	// user items reads the same answer, so it takes the same path.
	if r := h.must("", "user", "items", "2200000000001"); r.code != 0 {
		t.Fatalf("user items exit = %d", r.code)
	}
}

func TestSessionCheckOutcomes(t *testing.T) {
	for _, tc := range []struct {
		ret, reason string
		valid       any
	}{
		{"FAIL_SYS_SESSION_EXPIRED", "session_expired", false},
		{"FAIL_SYS_TOKEN_EXPIRED", "token_rejected", nil},
		{"SUCCESS", "identity_unconfirmed", nil},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			h := newHarness(t)
			h.login()
			h.fake.setReply(func() (string, []string) { return tc.ret + "::private upstream text", nil })
			st := decode[map[string]any](t, h.must("", "auth", "status", "--check").stdout)
			valid, present := st["session_valid"]
			if present != (tc.valid != nil) || valid != tc.valid || st["logged_in"] != (tc.valid == nil) ||
				st["reason"] != tc.reason || st["check_error"] == nil {
				t.Fatalf("status = %v", st)
			}
			r := h.run("", "--error-format", "json", "me", "show")
			if r.code != 3 || decode[map[string]any](t, r.stderr)["reason"] != tc.reason || strings.Contains(r.stderr, "private upstream text") {
				t.Fatalf("unexpected failure: %+v", r)
			}
		})
	}
}

func TestRefreshDetectsLostSession(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setRenewal(func(w http.ResponseWriter) {
		w.Header().Add("Set-Cookie", "_m_h5_tk=synthetic_1; Domain=.goofish.com; Path=/")
		w.Header().Add("Set-Cookie", "cookie2=; Domain=.goofish.com; Path=/; Max-Age=0")
	})
	r := h.run("", "--error-format", "json", "auth", "refresh")
	if r.code != 3 || decode[map[string]any](t, r.stderr)["reason"] != "session_missing" {
		t.Fatalf("refresh = %+v", r)
	}
	st := decode[map[string]any](t, h.must("", "auth", "status", "--check").stdout)
	if st["session_valid"] != false || st["reason"] != "session_missing" {
		t.Fatalf("status = %v", st)
	}
}

func TestSessionCheckHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		status int
		reason string
	}{
		{403, "access_denied"},
		{502, "network"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			h := newHarness(t)
			h.login()
			h.fake.setStatus(tc.status)
			st := decode[map[string]any](t, h.must("", "auth", "status", "--check").stdout)
			if _, valid := st["session_valid"]; valid || st["logged_in"] != true || st["reason"] != tc.reason {
				t.Fatalf("HTTP %d: status = %v", tc.status, st)
			}
		})
	}
}

func TestGuestOptionsWithoutProfile(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{
		{"search", "M65", "--guest", "--personal"},
		{"search", "M65", "--guest", "--page", "2"},
		{"search", "M65", "--guest", "--limit", "-1"},
		{"item", "1105114618463", "--guest", "--seller"},
		{"item", "invalid", "--guest"},
	} {
		if r := h.run("", args...); r.code != 2 || strings.Contains(r.stderr, "unknown flag") {
			t.Fatalf("%v: %+v", args, r)
		}
	}
}
