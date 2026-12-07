package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadMissingIsEmpty(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultProfile != "" || cfg.RequestInterval != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	want := Config{DefaultProfile: "work", RequestInterval: "3s", Proxy: "http://127.0.0.1:8080"}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want 0644", st.Mode().Perm())
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("request_intervall = \"3s\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected an error for a misspelled key")
	}
}

func TestRequestGap(t *testing.T) {
	if d, err := (Config{}).RequestGap(); err != nil || d != 0 {
		t.Fatalf("empty = %v %v", d, err)
	}
	if d, err := (Config{RequestInterval: "1500ms"}).RequestGap(); err != nil || d != 1500*time.Millisecond {
		t.Fatalf("1500ms = %v %v", d, err)
	}
	if _, err := (Config{RequestInterval: "2"}).RequestGap(); err == nil {
		t.Fatal("expected an error for a unitless duration")
	}
}

// TestCredentialsRoundTripAndMode covers the read path the store builds on: a
// credentials.toml the store writes decodes to the same profile, at 0600.
func TestCredentialsRoundTripAndMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.toml")
	s := Store{Path: path}
	entry := Session{GalletonID: "xianyu-abc", UserID: "2200000000001", Login: "小王", UpdatedAt: time.Now().UTC().Truncate(time.Second)}
	if _, err := s.Login(context.Background(), "default", entry, []string{"old-session"}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", st.Mode().Perm())
	}
	got, err := LoadCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Profiles["default"].GalletonID != "xianyu-abc" || got.Profiles["default"].Login != "小王" {
		t.Fatalf("got %+v", got)
	}
	if len(got.Profiles["default"].Replaced) != 1 || got.Profiles["default"].Replaced[0] != "old-session" {
		t.Fatalf("the retired session was not queued: %+v", got.Profiles["default"])
	}
}

func TestResolveProfileOrder(t *testing.T) {
	cfg := Config{DefaultProfile: "cfg"}
	t.Setenv("XIANYU_PROFILE", "")
	if got := ResolveProfile("flag", cfg); got != "flag" {
		t.Errorf("flag = %q", got)
	}
	t.Setenv("XIANYU_PROFILE", "env")
	if got := ResolveProfile("", cfg); got != "env" {
		t.Errorf("env = %q", got)
	}
	t.Setenv("XIANYU_PROFILE", "")
	if got := ResolveProfile("", cfg); got != "cfg" {
		t.Errorf("cfg = %q", got)
	}
	if got := ResolveProfile("", Config{}); got != "default" {
		t.Errorf("default = %q", got)
	}
}

func TestWriteAtomicModeAppliesToExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "new" {
		t.Errorf("content = %q", raw)
	}
}
