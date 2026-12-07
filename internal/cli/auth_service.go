package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/galleton"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// serviceTick is how often `auth service run` checks the engine;
// serviceStop ends it (tests only: nil never fires).
var (
	serviceTick = 10 * time.Second
	serviceStop <-chan struct{}
)

func (a *App) authServiceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Manage optional unattended session renewal",
		Long: `The bundled Galleton session engine holds the session while xianyu commands
run, and stops ten seconds after the last one exits. The engine's scheduler
keeps the mtop token fresh in that window, and every command rotates the token
on its own anyway, so unattended renewal is optional.

"enable" keeps the engine running between commands and at OS login (a systemd
user unit), for the one case that needs it: a script or watch loop that must
never find a stale token. The unit carries paths and XIANYU_PROXY, never a
credential.`,
	}
	run := &cobra.Command{Use: "run", Short: "Keep session renewal running until interrupted", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		// Attaches, and holds the renewals for any cooldown recorded while no
		// engine ran. During a cooldown the engine is never started, so wait it
		// out here: the unit would not run again until the next login.
		var c *galleton.Client
		for {
			var err error
			c, err = a.openEngine(cmd.Context(), a.sessionDir())
			if err == nil {
				break
			}
			var held *engineHeldError
			if !errors.As(err, &held) {
				return err
			}
			select {
			case <-cmd.Context().Done():
				return nil
			case <-serviceStop:
				return nil
			case <-time.After(serviceTick):
			}
		}
		defer c.Close()
		reported := map[string]time.Time{}
		tick := time.NewTicker(serviceTick)
		defer tick.Stop()
		for {
			select {
			case <-cmd.Context().Done():
				return nil
			case <-serviceStop:
				return nil
			case <-tick.C:
				probe, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
				err := c.Ping(probe)
				cancel()
				if err != nil {
					// Returning an error lets the installed unit restart.
					return err
				}
				if err := a.recordEngineBlocks(cmd.Context(), c, reported); err != nil {
					return err
				}
				// The engine caps a pause at 24 h while a cooldown can last
				// longer (Retry-After); keep extending it while one runs.
				if err := a.reconcileCooldown(cmd.Context(), c, false); err != nil {
					return err
				}
			}
		}
	}}
	cmd.AddCommand(run,
		&cobra.Command{Use: "enable", Short: "Enable unattended renewal at OS login", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			change, err := a.authServiceChange(cmd.Context(), true)
			if err != nil {
				return err
			}
			return a.Printer.Print(change)
		}},
		&cobra.Command{Use: "disable", Short: "Remove unattended renewal at OS login", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			change, err := a.authServiceChange(cmd.Context(), false)
			if err != nil {
				return err
			}
			return a.Printer.Print(change)
		}},
		&cobra.Command{Use: "status", Short: "Inspect the session engine without starting it", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			state := galleton.RuntimeStatus(cmd.Context(), a.sessionDir())
			state["startup_installed"] = a.serviceInstalled()
			return a.Printer.Print(state)
		}},
		&cobra.Command{Use: "stop", Short: "Stop an idle session engine without deleting credentials", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if galleton.Configured() {
				return output.Usagef("external daemon lifecycle is managed by its owner")
			}
			if _, err := os.Stat(a.sessionDir()); errors.Is(err, os.ErrNotExist) {
				return a.Printer.Print(map[string]bool{"stopped": true})
			}
			if err := galleton.Stop(cmd.Context(), a.sessionDir()); err != nil {
				return err
			}
			return a.Printer.Print(map[string]bool{"stopped": true})
		}},
	)
	return cmd
}

// enableService is the post-login hook.
func (a *App) enableService(ctx context.Context) error {
	_, err := a.authServiceChange(ctx, true)
	return err
}

// recordEngineBlocks starts the shared cooldown for the gateway when a
// scheduled renewal was blocked. Nothing else reports it: the engine only
// backs off that session, and no command saw the block. reported holds the
// retry time already handled per session, so one block counts once.
func (a *App) recordEngineBlocks(ctx context.Context, c *galleton.Client, reported map[string]time.Time) error {
	sessions, err := c.List(ctx)
	if err != nil {
		return err
	}
	until, err := a.Gate.Cooldown()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		// A retry time already past is a back-off the engine is about to end
		// with a new attempt, not a fresh block.
		if s.Status != "retry_wait" || s.Error == nil || s.Error.Code != "upstream_blocked" || !time.Now().Before(s.NextRefresh) || reported[s.ID].Equal(s.NextRefresh) {
			continue
		}
		if !until.IsZero() && !until.Before(s.NextRefresh) {
			if err := c.Pause(ctx, s.Provider, time.Until(until)); err != nil {
				return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", a.Client.Host(), managedError(err))
			}
			reported[s.ID] = s.NextRefresh
			continue
		}
		wait, err := a.Gate.Block("goofish's anti-bot system blocked the session engine's scheduled token renewal", time.Until(s.NextRefresh))
		if err != nil {
			return err
		}
		if err := c.Pause(ctx, s.Provider, wait); err != nil {
			return fmt.Errorf("could not pause the session engine for the cooldown on %s: %w", a.Client.Host(), managedError(err))
		}
		reported[s.ID] = s.NextRefresh
	}
	return nil
}

// serviceUnitPath is the systemd user unit, empty on a platform without
// systemd.
func (a *App) serviceUnitPath() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	dir, err := filepath.Abs(a.sessionDir())
	if err != nil {
		dir = a.sessionDir()
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(config.UserHome(), ".config")
	}
	name := "xianyu-session-" + hash8(dir) + ".service"
	return filepath.Join(base, "systemd", "user", name)
}

func (a *App) serviceInstalled() bool {
	p := a.serviceUnitPath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// serviceExec runs a service manager command; tests replace it.
var serviceExec = func(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}

// serviceChange is what one enable or disable did. It is returned, not printed:
// the caller renders one result, so `auth login --service` emits one JSON
// document instead of two.
type serviceChange struct {
	StartupEnabled bool   `json:"startup_enabled"`
	Platform       string `json:"platform"`
	Unit           string `json:"unit"`
	Path           string `json:"path"`
}

// authServiceChange installs or removes the systemd user unit and returns what
// it did.
func (a *App) authServiceChange(ctx context.Context, enable bool) (serviceChange, error) {
	path := a.serviceUnitPath()
	if path == "" {
		return serviceChange{}, output.Usagef("startup installation is only supported on linux with systemd; use `xianyu auth service run` with your process supervisor")
	}
	if galleton.Configured() {
		return serviceChange{}, output.Usagef("clear XIANYU_GALLETON_* overrides to manage the bundled engine's startup")
	}
	unit := filepath.Base(path)
	change := serviceChange{StartupEnabled: enable, Platform: "systemd", Unit: unit, Path: path}
	if !enable {
		if !a.serviceInstalled() {
			return change, nil
		}
		if err := serviceExec(ctx, "systemctl", "--user", "disable", "--now", unit); err != nil {
			return change, fmt.Errorf("systemctl failed: %w; the unit at %s was retained", err, path)
		}
		if err := os.Remove(path); err != nil {
			return change, err
		}
		if err := serviceExec(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return change, fmt.Errorf("systemctl failed: %w", err)
		}
		return change, nil
	}
	def, err := a.serviceUnit(path)
	if err != nil {
		return change, err
	}
	// Prove the engine starts before registering it with the user's session.
	if _, err := a.galletonClient(ctx); err != nil {
		return change, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return change, err
	}
	if err := config.WriteAtomic(path, []byte(def), 0o600); err != nil {
		return change, err
	}
	if err := serviceExec(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
		return change, fmt.Errorf("systemctl failed: %w; the unit at %s was retained for retry", err, path)
	}
	if err := serviceExec(ctx, "--user", "enable", "--now", unit); err != nil {
		return change, fmt.Errorf("systemctl failed: %w; the unit at %s was retained for retry", err, path)
	}
	return change, nil
}

// serviceUnit renders the unit. Every path is an absolute single-line path and
// is quoted the way systemd's own argument parser reads it, and the settings the
// engine needs to find the same vault and egress are written explicitly: a unit
// that inherited nothing would start against a different session directory, or
// leave through the wrong route. The unit holds a proxy URL, never a credential:
// a configured proxy is refused before this is called.
func (a *App) serviceUnit(path string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return "", err
	}
	dir, err := filepath.Abs(a.sessionDir())
	if err != nil {
		return "", err
	}
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(config.UserHome(), ".config")
	}
	settings := [][2]string{
		{"XDG_CONFIG_HOME", configHome},
		{"XIANYU_PROFILE", a.Profile},
		{"XIANYU_PROXY", proxyEnvValue(a.Proxy)},
	}
	for _, setting := range settings {
		for _, value := range setting {
			if strings.ContainsAny(value, "\r\n") {
				return "", output.Usagef("startup requires single-line settings")
			}
		}
	}
	for _, p := range []string{dir, exe, path, configHome} {
		if !filepath.IsAbs(p) || strings.ContainsAny(p, "\r\n") {
			return "", output.Usagef("startup requires absolute single-line paths")
		}
	}
	var env []string
	for _, setting := range settings {
		if setting[1] == "" {
			continue
		}
		env = append(env, "Environment="+systemdQuote(setting[0]+"="+setting[1]))
	}
	return "[Unit]\nDescription=xianyu-cli session renewal\n\n[Service]\nType=simple\n" +
		"WorkingDirectory=" + systemdQuote(filepath.Dir(exe)) + "\n" +
		"ExecStart=" + systemdQuote(exe) + " auth service run --no-input\n" +
		strings.Join(env, "\n") + "\n" +
		"Restart=on-failure\nRestartSec=10\n\n[Install]\nWantedBy=default.target\n", nil
}

// systemdQuote wraps a value so systemd's argument splitter keeps it one
// argument, whatever spaces or quotes it holds. A literal % is doubled, since
// systemd expands specifiers in a unit.
func systemdQuote(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\t", "\\t")
	return `"` + replacer.Replace(s) + `"`
}

// proxyEnvValue is the URL the engine's environment must carry, or empty for a
// direct connection.
func proxyEnvValue(p xianyu.Proxy) string {
	if p.URL == nil {
		return ""
	}
	return p.URL.String()
}
