package cli

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

const sharedServiceNote = "the service is shared by every program of this user that keeps logins with Galleton"

func (a *App) authServiceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Manage optional unattended session renewal",
		Long: `The session engine starts when a command needs the saved login and stops ten
minutes after the last use. Every command rotates the mtop token on its own, so
unattended renewal is optional.

"enable" keeps the engine running from OS login on: a systemd user unit on
Linux, a launch agent on macOS, a scheduled task on Windows.

The service is shared. Other tools of yours may keep their logins in the same
engine, so "disable" ends unattended renewal for them too. Saved logins stay.`,
	}
	cmd.AddCommand(
		&cobra.Command{Use: "enable", Short: "Enable unattended renewal at OS login", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			if _, err := a.Account.client(cmd.Context()); err != nil {
				return err
			}
			if err := a.enableService(cmd.Context()); err != nil {
				return err
			}
			return a.Printer.Print(serviceState{StartupEnabled: true, Note: sharedServiceNote})
		}},
		&cobra.Command{Use: "disable", Short: "Remove unattended renewal, also for other tools that share it", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.removeOldService(cmd.Context(), a.privateVault()); err != nil {
				return err
			}
			c, err := a.galletonIfPresent(cmd.Context())
			if err != nil {
				return managedError(err)
			}
			if c != nil {
				if _, err := runGalleton(cmd.Context(), "service", "remove"); err != nil {
					return err
				}
			}
			return a.Printer.Print(serviceState{Note: sharedServiceNote})
		}},
		&cobra.Command{Use: "status", Short: "Show whether unattended renewal is enabled", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			enabled, err := serviceEnabled(cmd.Context())
			if err != nil {
				return err
			}
			return a.Printer.Print(serviceState{StartupEnabled: enabled, Note: sharedServiceNote})
		}},
	)
	return cmd
}

type serviceState struct {
	StartupEnabled bool   `json:"startup_enabled"`
	Note           string `json:"note"`
}

// serviceEnabled starts nothing: the program only looks for the service's file.
func serviceEnabled(ctx context.Context) (bool, error) {
	if !galletonInstalled() {
		return false, nil
	}
	out, err := runGalleton(ctx, "service", "status")
	return strings.Contains(out, "true"), err
}

// enableService needs the installed engine, so call it after galletonClient.
func (a *App) enableService(ctx context.Context) error {
	_, err := runGalleton(ctx, "service", "install")
	return err
}

func runGalleton(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, galletonProgram(), args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	return stdout.String(), nil
}

// offerRenewalService is the post-login question about background renewal.
// want is "on", "off" or "" to ask.
func (a *App) offerRenewalService(ctx context.Context, want string) error {
	if want == "" {
		if !a.Interactive {
			return nil
		}
		if enabled, err := serviceEnabled(ctx); err != nil || enabled {
			return err
		}
		fmt.Fprint(a.Stderr, "Keep the session renewed in the background? [y/N] ")
		line, _ := bufio.NewReader(a.Stdin).ReadString('\n')
		if s := strings.ToLower(strings.TrimSpace(line)); s == "y" || s == "yes" {
			want = "on"
		}
	}
	if want != "on" {
		return nil
	}
	return a.enableService(ctx)
}
