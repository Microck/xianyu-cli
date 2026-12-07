// Package config owns everything the CLI persists outside the state database:
// XDG paths, config.toml (hand-edited, world-readable) and credentials.toml
// (which session-engine session each profile uses, 0600). The two files are
// kept apart so that sharing or committing a config never leaks a session.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/adrg/xdg"
	"github.com/pelletier/go-toml/v2"
)

const appDir = "xianyu-cli"

// Paths resolves where each file lives. XIANYU_CONFIG moves only config.toml;
// credentials and state follow XDG so a relocated config cannot point the CLI
// at someone else's secrets.
type Paths struct {
	ConfigFile      string
	CredentialsFile string
	StateDir        string
}

// DefaultPaths resolves the XDG locations, honouring XIANYU_CONFIG.
func DefaultPaths() Paths {
	// adrg/xdg snapshots the environment at init; re-read it so XDG_* set by
	// the caller's environment (or a test) is honoured at call time.
	xdg.Reload()
	p := Paths{
		ConfigFile:      filepath.Join(xdg.ConfigHome, appDir, "config.toml"),
		CredentialsFile: filepath.Join(xdg.ConfigHome, appDir, "credentials.toml"),
		StateDir:        filepath.Join(xdg.StateHome, appDir),
	}
	if v := os.Getenv("XIANYU_CONFIG"); v != "" {
		p.ConfigFile = v
	}
	return p
}

// Config is config.toml. It holds nothing secret: the cookies live in the
// session engine's vault.
type Config struct {
	DefaultProfile string `toml:"default_profile,omitempty" json:"default_profile,omitempty"`
	// RequestInterval is the minimum gap between two mtop calls, shared by
	// every process ("2s" when empty; floor 350ms).
	RequestInterval string `toml:"request_interval,omitempty" json:"request_interval,omitempty"`
	// Proxy routes all Goofish traffic through http(s)/socks5(h) and never
	// falls back to a direct connection. XIANYU_PROXY overrides it. No
	// credentials here: this file is world-readable.
	Proxy string `toml:"proxy,omitempty" json:"proxy,omitempty"`
	// Currency is the code prices are converted into for display. Empty and
	// "CNY" both mean no conversion and no network call; any other code needs
	// the ECB's reference rates.
	Currency string `toml:"currency,omitempty" json:"currency,omitempty"`
	// DefaultAgent is the shopping agent `xianyu agent` links when --agent is
	// absent. Empty means every agent is listed.
	DefaultAgent string `toml:"default_agent,omitempty" json:"default_agent,omitempty"`
}

// PriceCurrency is the target currency for prices: empty when the prices stay
// in yuan.
func (c Config) PriceCurrency() string {
	if c.Currency == "" || strings.EqualFold(c.Currency, "CNY") {
		return ""
	}
	return strings.ToUpper(c.Currency)
}

// RequestGap parses request_interval; zero when it is unset.
func (c Config) RequestGap() (time.Duration, error) {
	if c.RequestInterval == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(c.RequestInterval)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration like 2s", c.RequestInterval)
	}
	return d, nil
}

// Load reads config.toml. A missing file is an empty config, not an error.
// Unknown keys are errors so typos surface instead of silently doing nothing.
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	return decodeConfig(path, raw)
}

func decodeConfig(path string, raw []byte) (Config, error) {
	var cfg Config
	if len(raw) == 0 {
		return cfg, nil
	}
	dec := toml.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func encodeConfig(cfg Config) ([]byte, error) { return toml.Marshal(cfg) }

// Save writes config.toml.
func Save(path string, cfg Config) error {
	out, err := encodeConfig(cfg)
	if err != nil {
		return err
	}
	return WriteAtomic(path, out, 0o644)
}

// Session is one profile's login. The cookies are not here: they live in the
// Galleton session engine's encrypted vault, which holds them and rotates the
// mtop token. GalletonID names the profile's session there; the rest is
// non-secret metadata recorded at login.
type Session struct {
	GalletonID string `toml:"galleton_id" json:"session_id"`
	// Replaced are engine sessions an earlier login replaced but could not
	// delete; the next command that reaches the engine deletes them.
	Replaced []string `toml:"replaced_galleton_ids,omitempty" json:"-"`
	// UserID is goofish's `unb`, the numeric account id.
	UserID string `toml:"user_id" json:"user_id"`
	// Login is the account's nickname at login (the `tracknick` cookie).
	Login     string    `toml:"login" json:"login"`
	UpdatedAt time.Time `toml:"updated_at" json:"updated_at"`
}

// Credentials is credentials.toml, mode 0600.
type Credentials struct {
	// Forget are engine sessions of profiles that logout or profile remove
	// already dropped from this file but the engine has not deleted yet; the
	// next command that reaches the engine deletes them. Dropping the profile
	// first means the file never names a session that is already gone.
	Forget   []string           `toml:"forget_galleton_ids,omitempty"`
	Profiles map[string]Session `toml:"profiles"`
}

// LoadCredentials reads credentials.toml; a missing file is empty.
func LoadCredentials(path string) (Credentials, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Credentials{Profiles: map[string]Session{}}, nil
	}
	if err != nil {
		return Credentials{Profiles: map[string]Session{}}, err
	}
	return decodeCredentials(path, raw)
}

func decodeCredentials(path string, raw []byte) (Credentials, error) {
	creds := Credentials{Profiles: map[string]Session{}}
	if len(raw) > 0 {
		if err := toml.Unmarshal(raw, &creds); err != nil {
			return creds, fmt.Errorf("%s: %w", path, err)
		}
	}
	if creds.Profiles == nil {
		creds.Profiles = map[string]Session{}
	}
	return creds, nil
}

func encodeCredentials(creds Credentials) ([]byte, error) { return toml.Marshal(creds) }

// WriteAtomic writes to a sibling temp file and renames, so a crash never
// leaves a half-written file. The mode is applied before any bytes land, and
// again afterwards in case the file already existed.
func WriteAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return os.Chmod(path, mode)
}

// ResolveProfile picks the active profile name: flag, then env, then config
// default, then "default".
func ResolveProfile(flag string, cfg Config) string {
	switch {
	case flag != "":
		return flag
	case os.Getenv("XIANYU_PROFILE") != "":
		return os.Getenv("XIANYU_PROFILE")
	case cfg.DefaultProfile != "":
		return cfg.DefaultProfile
	}
	return "default"
}

// UserHome is the home directory, or "." if it cannot be determined.
func UserHome() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}
