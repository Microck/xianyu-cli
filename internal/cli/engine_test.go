package cli_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	galleton "github.com/Microck/galleton/client"

	"github.com/Microck/xianyu-cli/internal/filelock"
)

// These tests run the CLI against the real session engine and the provider it
// really registers. goofish is a local HTTPS server that the engine reaches
// through a local proxy, so no request can leave the machine.

const goofishHost = "h5api.m.goofish.com"

// engineProgram is the Galleton that go.mod names, built once.
var engineProgram string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "xianyu-test-")
	if err != nil {
		panic(err)
	}
	engineProgram = filepath.Join(dir, "galleton")
	if out, err := exec.Command("go", "build", "-o", engineProgram, "github.com/Microck/galleton/cmd/galleton").CombinedOutput(); err != nil {
		panic(fmt.Sprintf("build galleton: %v\n%s", err, out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// systemctl stands in for the user's service manager, which a test must never
// touch. Starting the unit runs its command, as systemd would. The new process
// must not keep the caller's output open, or the caller waits for it forever.
const systemctl = `#!/bin/sh
echo "$*" >> "$HOME/systemctl.log"
if [ "$2" = start ]; then
	line=$(sed -n 's/^ExecStart=//p' "$XDG_CONFIG_HOME/systemd/user/$3")
	sh -c "exec $line" >/dev/null 2>&1 &
fi
`

// installEngine puts the real engine where an earlier login would have, and
// stops the daemon that the test starts.
func (h *harness) installEngine() {
	h.t.Helper()
	bin := filepath.Join(h.engineDir(), "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		h.t.Fatal(err)
	}
	program, err := os.ReadFile(engineProgram)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "galleton"), program, 0o700); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) engineDir() string { return filepath.Join(h.home, "config", "galleton") }

// engine is a direct connection to the running engine, nil when it is stopped.
func (h *harness) engine() *galleton.Client { return engineAt(h.t, h.engineDir()) }

func engineAt(t *testing.T, dir string) *galleton.Client {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "endpoint.json"))
	if err != nil {
		return nil
	}
	var endpoint struct{ URL string }
	if err := json.Unmarshal(raw, &endpoint); err != nil {
		t.Fatal(err)
	}
	c, err := galleton.FromDir(endpoint.URL, dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func stopEngine(t *testing.T, dir string) {
	t.Helper()
	c := engineAt(t, dir)
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Errorf("stop the engine: %v", err)
		return
	}
	lock, err := filelock.Acquire(ctx, filepath.Join(dir, "daemon.lock"))
	if err != nil {
		t.Errorf("the engine did not stop: %v", err)
	}
	filelock.Release(lock)
}

func (h *harness) sessions() []galleton.Metadata {
	h.t.Helper()
	list, err := h.engine().List(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return list
}

// paused is how long the engine still holds the goofish provider.
func (h *harness) paused() time.Duration {
	h.t.Helper()
	providers, err := h.engine().Providers(context.Background())
	if err != nil || len(providers) != 1 || providers[0].Name != "goofish" {
		h.t.Fatalf("providers = %+v, %v", providers, err)
	}
	if providers[0].PausedUntil == nil {
		return 0
	}
	return time.Until(*providers[0].PausedUntil)
}

// authority issues the fixture's certificate; the engine trusts it through
// SSL_CERT_FILE.
var authority = sync.OnceValues(func() (tls.Certificate, []byte) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{goofishHost},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
})

// egress is a proxy that delivers goofish's traffic to the fixture and refuses
// everything else. It returns its host:port and what it was asked for.
func egress(t *testing.T, gateway string) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic ")
		if raw, err := base64.StdEncoding.DecodeString(user); err == nil {
			user = string(raw)
		}
		mu.Lock()
		seen = append(seen, user+"@"+r.Host)
		mu.Unlock()
		if r.Method != http.MethodConnect || r.Host != goofishHost+":443" {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		up, err := net.Dial("tcp", gateway)
		if err != nil {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		defer up.Close()
		down, early, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer down.Close()
		_, _ = io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() { _, _ = io.Copy(up, early); up.Close() }()
		_, _ = io.Copy(down, up)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func TestPinnedEngineIsTheOneInGoMod(t *testing.T) {
	raw, err := os.ReadFile("galleton.json")
	if err != nil {
		t.Fatal(err)
	}
	built, err := exec.Command(engineProgram, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := decode[galleton.Release](t, string(raw)).Version; got != strings.TrimSpace(string(built)) {
		t.Errorf("galleton.json pins %s, go.mod %s", got, built)
	}
}

// TestNothingIsInstalledWithoutALogin covers a machine that never logged in:
// asking about the login must not download the engine.
func TestNothingIsInstalledWithoutALogin(t *testing.T) {
	h := newHarness(t)
	if err := os.RemoveAll(h.engineDir()); err != nil {
		t.Fatal(err)
	}
	h.must("", "--help")
	h.must("", "auth", "status")
	h.must("", "auth", "status", "--check")
	h.must("", "auth", "logout")
	h.must("", "auth", "service", "status")
	h.must("", "auth", "service", "disable")
	h.must("", "cooldown", "clear", "--yes")
	h.must("", "config", "set", "request_interval", "1s")
	if r := h.run("", "auth", "service", "enable"); r.code != 3 {
		t.Errorf("enable without a login: exit %d\n%s", r.code, r.stderr)
	}
	// credentials.toml survived, the engine did not: not logged in either.
	creds := "[profiles.default]\ngalleton_id = 'xianyu-gone'\nuser_id = '1'\nlogin = 'n'\nupdated_at = 2026-01-01T00:00:00Z\n"
	if err := os.MkdirAll(filepath.Dir(h.credentialsFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.credentialsFile(), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := h.run("", "search", "x"); r.code != 3 || !strings.Contains(r.stderr, "auth login") {
		t.Errorf("search: %+v", r)
	}
	if st := decode[map[string]any](t, h.must("", "auth", "status", "--check").stdout); st["session_valid"] != false {
		t.Errorf("status = %v", st)
	}
	h.must("", "auth", "logout")
	if _, err := os.Stat(h.engineDir()); !os.IsNotExist(err) {
		t.Errorf("the engine directory was created: %v", err)
	}
}

func TestEverythingLeavesThroughTheProxy(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.must("", "search", "x")
	seen := h.proxied()
	if len(seen) == 0 {
		t.Fatal("nothing used the proxy")
	}
	for _, s := range seen {
		if s != "user:proxy-secret@"+goofishHost+":443" {
			t.Errorf("proxy saw %q", s)
		}
	}
	err := filepath.WalkDir(h.home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if bytes.Contains(raw, []byte("proxy-secret")) || bytes.Contains(raw, []byte("real-session")) {
			t.Errorf("%s holds a secret in plain text", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestAnotherProxyNeedsTheUsersWord: a login must not show goofish another
// address because one shell lacks a variable.
func TestAnotherProxyNeedsTheUsersWord(t *testing.T) {
	h := newHarness(t)
	h.login()
	other, seen := egress(t, h.fake.addr)
	t.Setenv("XIANYU_PROXY", "http://"+other)
	r := h.run("", "search", "x")
	if r.code != 2 || !strings.Contains(r.stderr, "auth refresh") {
		t.Fatalf("search through another proxy: %+v", r)
	}
	if len(seen()) != 0 {
		t.Fatal("the login left through the other proxy")
	}
	h.must("", "auth", "refresh")
	h.must("", "search", "x")
	if len(seen()) == 0 {
		t.Error("auth refresh did not move the login")
	}
	// Setting it in the config is the same decision.
	third, seenThird := egress(t, h.fake.addr)
	t.Setenv("XIANYU_PROXY", "")
	h.must("", "config", "set", "proxy", third)
	h.must("", "search", "x")
	if len(seenThird()) == 0 {
		t.Error("config set proxy did not move the login")
	}
	// A logout reaches the engine whatever the proxy is.
	t.Setenv("XIANYU_PROXY", "http://"+other)
	h.must("", "auth", "logout")
	if list := h.sessions(); len(list) != 0 {
		t.Errorf("sessions left: %+v", list)
	}
}

// TestEngineBlockStartsTheCooldown: a block that only the engine saw, between
// commands, stops the next command before it sends anything.
func TestEngineBlockStartsTheCooldown(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setRenewal(func(w http.ResponseWriter) {
		fmt.Fprint(w, `{"ret":["RGV587_ERROR::SM::blocked"],"data":{}}`)
	})
	if _, err := h.engine().Refresh(context.Background(), h.sessions()[0].ID); err == nil {
		t.Fatal("the renewal was not blocked")
	}
	before := len(h.fake.sent())
	if r := h.run("", "search", "x"); r.code != 5 {
		t.Fatalf("search after an engine block: %+v", r)
	}
	if len(h.fake.sent()) != before {
		t.Error("a request went out after the block")
	}
	if left := h.paused(); left < 2*time.Hour {
		t.Errorf("the engine is paused for %s", left)
	}
	// Lifted means lifted: the engine still reports the same block.
	h.fake.setRenewal(nil)
	h.must("", "cooldown", "clear", "--yes")
	if left := h.paused(); left > 0 {
		t.Errorf("still paused for %s", left)
	}
	h.must("", "search", "x")
}

// TestCooldownSurvivesAnEngineRestart: the engine may be started by another
// program during the cooldown, and must not renew then.
func TestCooldownSurvivesAnEngineRestart(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setReply(func() (string, []string) { return "RGV587_ERROR::SM::blocked", nil })
	if r := h.run("", "search", "x"); r.code != 5 {
		t.Fatalf("search: %+v", r)
	}
	stopEngine(t, h.engineDir())
	if out, err := exec.Command(filepath.Join(h.engineDir(), "bin", "galleton"), "up", "--dir", h.engineDir()).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if left := h.paused(); left < 2*time.Hour {
		t.Errorf("after a restart the engine is paused for %s", left)
	}
}

func TestSharedService(t *testing.T) {
	h := newHarness(t)
	h.must(cookieExport, "auth", "login", "--cookies-stdin", "--service")
	enabled := func() any {
		return decode[map[string]any](t, h.must("", "auth", "service", "status").stdout)["startup_enabled"]
	}
	if enabled() != true {
		t.Fatal("auth login --service did not enable the service")
	}
	h.must("", "search", "x")
	r := h.must("", "auth", "service", "disable")
	if !strings.Contains(r.stdout, "shared") {
		t.Errorf("disable does not say that the service is shared: %s", r.stdout)
	}
	if enabled() != false {
		t.Error("the service is still enabled")
	}
	h.must("", "search", "x") // the login is kept
}

// oldVersion starts the Galleton that xianyu-cli 0.2.0 bundled, with the
// configuration it wrote and the given proxy, holding a login for every profile.
// It returns the state directory and a function that stops the engine the way
// the older version did, and leaves it running.
func (h *harness) oldVersion(proxy string, profiles ...string) (string, func()) {
	t := h.t
	t.Helper()
	old := filepath.Join(h.home, "config", "xianyu-cli", "galleton")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	adapter, err := os.ReadFile("testdata/adapters-v0.2.0.json")
	if err != nil {
		t.Fatal(err)
	}
	// The older version passed the proxy in the environment, for the variable
	// that its configuration named.
	if proxy != "" {
		adapter = bytes.Replace(adapter, []byte(`"keep_alive": true`), []byte(`"proxy_env": "XIANYU_GALLETON_PROXY", "keep_alive": true`), 1)
	}
	config := filepath.Join(old, "adapters.json")
	if err := os.WriteFile(config, adapter, 0o600); err != nil {
		t.Fatal(err)
	}
	program := oldEngine(t)
	if out, err := exec.Command(program, "init", "--dir", old).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Its host process held this lock while the engine ran.
	host, err := filelock.Acquire(t.Context(), filepath.Join(old, "host.lock"))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	serve := exec.Command(program, "serve", "--dir", old, "--config", config, "--listen", addr)
	serve.Env = append(os.Environ(), "XIANYU_GALLETON_PROXY="+proxy)
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	endpoint := filepath.Join(old, "endpoint.json")
	go func() { _ = serve.Wait(); os.Remove(endpoint); filelock.Release(host); close(exited) }()
	t.Cleanup(func() { _ = serve.Process.Kill(); <-exited })
	sum := sha256.Sum256([]byte(string(adapter) + "\x00" + proxy))
	if err := os.WriteFile(endpoint, fmt.Appendf(nil, `{"url":"http://%s","version":"v0.1.2","config":"%x"}`, addr, sum), 0o600); err != nil {
		t.Fatal(err)
	}
	creds := ""
	for _, name := range profiles {
		login := galleton.Credentials{Provider: "goofish", CookieOrigin: "https://www.goofish.com",
			SetCookies: []string{"cookie2=old-" + name + "; Domain=.goofish.com; Path=/", "unb=2200000000001; Domain=.goofish.com; Path=/"}}
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if _, err = engineAt(t, old).Connect(t.Context(), "xianyu-old-"+name, login); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
		}
		creds += "[profiles." + name + "]\ngalleton_id = 'xianyu-old-" + name + "'\nuser_id = '2200000000001'\nlogin = '小王'\nupdated_at = 2026-01-01T00:00:00Z\n"
	}
	if err := os.WriteFile(h.credentialsFile(), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	return old, func() { stopEngine(t, old); <-exited }
}

func gone(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the older version's directory is still there: %v", err)
	}
}

func TestAdoptsTheLoginOfTheOlderVersion(t *testing.T) {
	h := newHarness(t)
	old, _ := h.oldVersion(os.Getenv("XIANYU_PROXY"), "default")
	r := h.must("", "me", "show") // also stops the older engine
	if !strings.Contains(r.stdout, "2200000000001") || r.stderr != "" {
		t.Fatalf("me show: %+v", r)
	}
	if got := h.fake.sent(); !strings.Contains(got[len(got)-1].Cookie, "cookie2=old-default") {
		t.Errorf("the request carried %q", got[len(got)-1].Cookie)
	}
	gone(t, old)
}

// TestOldLoginKeepsItsProxy: the first command after an upgrade must not show
// goofish another address because its shell lacks the variable that the older
// version's engine was started with.
func TestOldLoginKeepsItsProxy(t *testing.T) {
	for _, running := range []bool{true, false} {
		t.Run(fmt.Sprintf("running=%v", running), func(t *testing.T) {
			h := newHarness(t)
			proxy := os.Getenv("XIANYU_PROXY")
			old, stop := h.oldVersion(proxy, "default")
			// A running engine tells one proxy from another, a stopped one only
			// whether there was any.
			other, seen := egress(t, h.fake.addr)
			t.Setenv("XIANYU_PROXY", "http://"+other)
			if !running {
				stop()
				t.Setenv("XIANYU_PROXY", "")
			}
			before := len(h.fake.sent())
			for _, args := range [][]string{{"search", "x"}, {"auth", "login", "--cookies-stdin", "--no-service", "--profile", "alt"}} {
				if r := h.run(cookieExport, args...); r.code != 2 || !strings.Contains(r.stderr, "auth refresh") {
					t.Fatalf("%v: %+v", args, r)
				}
			}
			if len(seen()) != 0 || len(h.fake.sent()) != before {
				t.Fatal("something was sent")
			}
			t.Setenv("XIANYU_PROXY", proxy)
			r := h.must("", "search", "x")
			if running == strings.Contains(r.stderr, "did not record which proxy") {
				t.Errorf("stderr: %s", r.stderr)
			}
			gone(t, old)
		})
	}
}

func TestRefreshMovesAnOldLoginToThisProxy(t *testing.T) {
	h := newHarness(t)
	old, _ := h.oldVersion(os.Getenv("XIANYU_PROXY"), "default")
	other, seen := egress(t, h.fake.addr)
	t.Setenv("XIANYU_PROXY", "http://"+other)
	h.must("", "auth", "refresh")
	if len(seen()) == 0 {
		t.Error("the login does not use the new proxy")
	}
	gone(t, old)
}

// breakVault makes the shared engine unable to read the older version's logins.
func breakVault(t *testing.T, old string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(old, "*.session-*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no session files: %v", err)
	}
	for _, f := range files {
		if err := os.WriteFile(f, []byte("broken"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLogoutDeletesALoginThatDidNotMove, whatever kept it from moving.
func TestLogoutDeletesALoginThatDidNotMove(t *testing.T) {
	for _, why := range []string{"broken", "other proxy"} {
		t.Run(why, func(t *testing.T) {
			h := newHarness(t)
			old, stop := h.oldVersion(os.Getenv("XIANYU_PROXY"), "default")
			if why == "broken" {
				stop()
				breakVault(t, old)
			} else {
				t.Setenv("XIANYU_PROXY", "")
			}
			if r := h.run("", "search", "x"); r.code == 0 {
				t.Fatalf("search: %+v", r)
			}
			h.must("", "auth", "logout")
			gone(t, old)
		})
	}
}

// TestALogoutKeepsTheOtherOldLogins: the vault cannot be opened up, so a logout
// of one profile says that its login is still there, and the login is deleted
// as soon as the other one has moved.
func TestALogoutKeepsTheOtherOldLogins(t *testing.T) {
	h := newHarness(t)
	proxy := os.Getenv("XIANYU_PROXY")
	old, _ := h.oldVersion(proxy, "default", "alt")
	t.Setenv("XIANYU_PROXY", "")
	if r := h.run("", "auth", "logout"); r.code == 0 || !strings.Contains(r.stderr, old) || !strings.Contains(r.stderr, `"alt"`) {
		t.Fatalf("logout: %+v", r)
	}
	t.Setenv("XIANYU_PROXY", proxy)
	h.must("", "search", "x", "--profile", "alt")
	gone(t, old)
	if list := h.sessions(); len(list) != 1 || list[0].ID != "xianyu-old-alt" {
		t.Errorf("sessions: %+v", list)
	}
}

// TestAReplacedOldLoginDoesNotComeBack: a new login takes the place of one that
// could not be moved, which must not move in later.
func TestAReplacedOldLoginDoesNotComeBack(t *testing.T) {
	h := newHarness(t)
	old, stop := h.oldVersion(os.Getenv("XIANYU_PROXY"), "default")
	stop()
	breakVault(t, old)
	if r := h.login(); !strings.Contains(r.stderr, "could not be moved") {
		t.Errorf("login: %+v", r)
	}
	gone(t, old)
	if r := h.must("", "search", "x"); r.stderr != "" {
		t.Errorf("search: %s", r.stderr)
	}
	h.must("", "auth", "logout")
	if list := h.sessions(); len(list) != 0 {
		t.Errorf("sessions left: %+v", list)
	}
}

// TestALoginDoesNotMoveOtherProfiles: they share the proxy setting.
func TestALoginDoesNotMoveOtherProfiles(t *testing.T) {
	h := newHarness(t)
	h.login()
	other, seen := egress(t, h.fake.addr)
	t.Setenv("XIANYU_PROXY", "http://"+other)
	for _, args := range [][]string{{"--cookies-stdin"}, {}} {
		r := h.run(cookieExport, append([]string{"auth", "login", "--no-service", "--profile", "alt"}, args...)...)
		if r.code != 2 || !strings.Contains(r.stderr, "auth refresh") {
			t.Errorf("login %v: %+v", args, r)
		}
	}
	if len(seen()) != 0 {
		t.Error("something left through the other proxy")
	}
}

// oldEngine builds Galleton v0.1.2.
func oldEngine(t *testing.T) string {
	t.Helper()
	raw, err := exec.Command("go", "mod", "download", "-json", "github.com/Microck/galleton@v0.1.2").Output()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "galleton")
	build := exec.Command("go", "build", "-o", program, "./cmd/galleton")
	build.Dir = decode[struct{ Dir string }](t, string(raw)).Dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return program
}

func skipWithoutTestTrust(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the engine trusts the fixture's certificate through SSL_CERT_FILE, which only Linux reads")
	}
}
