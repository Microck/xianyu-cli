package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLoginSurvivesAnUnwritableConfig pins finding 2's bug: a failed config.toml
// write happened after credentials.toml was already published, and the caller
// then forgot the new engine session and claimed the old one survived. The
// profile now commits first; a config failure is reported as partial success
// and the session stays usable.
func TestLoginSurvivesAnUnwritableConfig(t *testing.T) {
	h := newHarness(t)
	// config.toml is relocated into its own read-only directory, so the import
	// lands in credentials.toml and only the default-profile selection fails.
	cfgDir := filepath.Join(h.home, "locked")
	if err := os.MkdirAll(cfgDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0o700) })
	t.Setenv("XIANYU_CONFIG", filepath.Join(cfgDir, "config.toml"))
	export := `[{"name":"unb","value":"2200000000001","domain":".goofish.com","path":"/"},
	{"name":"cookie2","value":"real-session","domain":".goofish.com","path":"/"}]`
	r := h.run(export, "auth", "login", "--cookies-stdin", "--no-service")
	// Exit 0: the config file's default-profile selection cannot be written,
	// but a warning is the honest report and the login itself succeeded.
	if r.code != 0 {
		t.Fatalf("exit = %d: the login failed instead of reporting partial success\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, "default profile") {
		t.Errorf("the warning should name the partial success: %s", r.stderr)
	}
	// The profile is still usable: the login is not rolled back by a config
	// failure that came after it.
	st := decode[map[string]any](t, h.must("", "auth", "status").stdout)
	if st["logged_in"] != true {
		t.Fatalf("the login was lost: %v", st)
	}
	if list := h.sessions(); len(list) != 1 {
		t.Errorf("the committed session was deleted: %+v", list)
	}
}

// TestABlockPausesTheEngine: the engine's own scheduler must not renew during
// the shared cooldown, and a login is refused before the import.
func TestABlockPausesTheEngine(t *testing.T) {
	h := newHarness(t)
	h.login()
	// Record a cooldown the way a block does.
	h.fake.setReply(func() (string, []string) { return "RGV587_ERROR::SM::blocked", nil })
	if r := h.run("", "search", "x"); r.code != 5 {
		t.Fatalf("exit = %d, want 5\n%s", r.code, r.stderr)
	}
	h.fake.setReply(nil)
	if left := h.paused(); left < 2*time.Hour {
		t.Errorf("the engine is paused for %s", left)
	}
	before := len(h.fake.sent())
	if r := h.run(cookieExport, "auth", "login", "--cookies-stdin", "--no-service"); r.code != 5 {
		t.Fatalf("login exit = %d, want 5 during the cooldown\n%s", r.code, r.stderr)
	}
	if len(h.fake.sent()) != before || len(h.sessions()) != 1 {
		t.Error("the login was imported or used during the cooldown")
	}
}

// TestCooldownClearResumesTheEngine: the clear also lifts the engine's pause,
// and prints the status it lifted under `before`.
func TestCooldownClearResumesTheEngine(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.setReply(func() (string, []string) { return "RGV587_ERROR::SM::blocked", nil })
	h.run("", "search", "x")
	h.fake.setReply(nil)
	r := h.must("", "cooldown", "clear", "--yes")
	v := decode[map[string]any](t, r.stdout)
	if v["blocked"] != false {
		t.Errorf("after clear, blocked = %v", v["blocked"])
	}
	before, ok := v["before"].(map[string]any)
	if !ok || before["blocked"] != true {
		t.Errorf("before = %v, want the lifted cooldown", v["before"])
	}
	// The engine's pause is gone, so the next command may send again.
	if r := h.must("", "search", "x"); r.code != 0 {
		t.Errorf("a search after clear failed: %d\n%s", r.code, r.stderr)
	}
}
