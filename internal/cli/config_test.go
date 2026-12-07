package cli

import (
	"path/filepath"
	"testing"

	"github.com/Microck/xianyu-cli/internal/config"
)

// setConfig runs the same setter `config set` runs, so the tests pin the code
// the command uses rather than a copy of it.
func setConfig(cfg config.Config, key, value string) (config.Config, error) {
	k, ok := lookupConfigKey(key)
	if !ok {
		return cfg, errUnknownKey(key)
	}
	if err := k.set(&cfg, value); err != nil {
		return cfg, err
	}
	return cfg, nil
}

type unknownKeyError string

func (e unknownKeyError) Error() string { return string(e) }

func errUnknownKey(key string) error { return unknownKeyError(key) }

// TestConfigSetKeepsAProfileNamedTrue pins finding 7's bug: the old setter
// guessed types, so the profile name `true` was stored as a Boolean and then
// rejected when the file was decoded back into the known struct.
func TestConfigSetKeepsAProfileNamedTrue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	cfg, err := setConfig(config.Config{}, "default_profile", "true")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultProfile != "true" {
		t.Fatalf("default_profile = %q, want the literal name", cfg.DefaultProfile)
	}
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	reloaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("the saved file does not load: %v", err)
	}
	if reloaded.DefaultProfile != "true" {
		t.Errorf("reloaded default_profile = %q", reloaded.DefaultProfile)
	}
}

// TestConfigSetRejectsTheIntervalFloor pins the one rule the setter owns: a gap
// below the floor is refused before it lands on disk.
func TestConfigSetRejectsTheIntervalFloor(t *testing.T) {
	cfg, err := setConfig(config.Config{}, "request_interval", "10ms")
	if err == nil {
		t.Fatal("expected the floor to reject 10ms")
	}
	if cfg.RequestInterval != "" {
		t.Errorf("the rejected value was stored: %q", cfg.RequestInterval)
	}
	if _, err := setConfig(config.Config{}, "request_interval", "3s"); err != nil {
		t.Errorf("3s: %v", err)
	}
}

// TestConfigSetRejectsProxyCredentials keeps config.toml world-readable: a
// proxy with credentials is refused there and must come from XIANYU_PROXY.
func TestConfigSetRejectsProxyCredentials(t *testing.T) {
	if _, err := setConfig(config.Config{}, "proxy", "http://user:pass@127.0.0.1:8080"); err == nil {
		t.Fatal("expected a credentialed proxy to be refused")
	}
	got, err := setConfig(config.Config{}, "proxy", "127.0.0.1:8080")
	if err != nil {
		t.Fatalf("a plain proxy: %v", err)
	}
	if got.Proxy != "127.0.0.1:8080" {
		t.Errorf("proxy = %q", got.Proxy)
	}
}

// TestConfigSetRejectsUnknownKeys pins that there is one key list.
func TestConfigSetRejectsUnknownKeys(t *testing.T) {
	if _, err := setConfig(config.Config{}, "request_intervall", "3s"); err == nil {
		t.Fatal("expected an unknown key to be refused")
	}
	if _, ok := lookupConfigKey("request_intervall"); ok {
		t.Error("an unknown key was found")
	}
}
