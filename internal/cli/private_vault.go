package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	galleton "github.com/Microck/galleton/client"

	"github.com/Microck/xianyu-cli/internal/config"
	"github.com/Microck/xianyu-cli/internal/filelock"
)

// This file moves the logins of xianyu-cli 0.2.0 and older, which ran a session
// engine of its own next to credentials.toml. Delete it, with its calls, once
// users of those versions have upgraded.

// privateVault is the older version's state directory, empty when there is
// none. Its key marks it: that file is the first to go once the logins moved.
func (a *App) privateVault() string {
	dir, err := filepath.Abs(filepath.Join(filepath.Dir(a.Paths.CredentialsFile), "galleton"))
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, "master.key")); err != nil {
		return ""
	}
	return dir
}

// samePrivateProxy reports whether the older version's engine last used proxy.
// It never saved the address in the clear: a running engine published a hash
// that covers it, a stopped one only left whether there was a proxy. certain is
// false when both used one and the older address is unknown.
func samePrivateProxy(dir, proxy string) (same, certain bool) {
	adapters, err := os.ReadFile(filepath.Join(dir, "adapters.json"))
	if err != nil {
		return true, true // its engine never ran, so no login left from here
	}
	var endpoint struct {
		Config string `json:"config"`
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "endpoint.json")); err == nil && json.Unmarshal(raw, &endpoint) == nil && endpoint.Config != "" {
		sum := sha256.Sum256([]byte(string(adapters) + "\x00" + proxy))
		return endpoint.Config == hex.EncodeToString(sum[:]), true
	}
	used := strings.Contains(string(adapters), `"proxy_env"`)
	return used == (proxy != ""), !used
}

// adoptPrivateVault moves the older version's logins into the shared engine c,
// so nobody logs in again. A failure is a warning: the logins stay where they
// are, the next command tries again, and `auth login` must keep working.
func (a *App) adoptPrivateVault(ctx context.Context, c *galleton.Client, dir string) error {
	err := a.closeVault(ctx, dir, func(ctx context.Context) error {
		moved, err := c.Adopt(ctx, dir)
		if err != nil || len(moved.Kept) == 0 {
			return err
		}
		if err := a.vaultUnused(ctx, c); err != nil {
			return fmt.Errorf("the session engine refused %s (%s)", moved.Kept[0].ID, moved.Kept[0].Reason)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(a.Stderr, "xianyu: the login saved by the previous version could not be moved and is still in %s: %v. Stop other running xianyu commands and try again, or run `xianyu auth login`\n", dir, err)
	}
	return err
}

// vaultUnused is an error while a profile's login is not in the shared engine,
// so only the older version's vault can have it. c is nil without an engine.
func (a *App) vaultUnused(ctx context.Context, c *galleton.Client) error {
	for name, s := range a.Creds.Profiles {
		var err error = &galleton.Error{Status: http.StatusNotFound}
		if c != nil {
			_, err = c.Status(ctx, s.GalletonID)
		}
		if isNotFound(err) {
			return fmt.Errorf("profile %q still needs it", name)
		} else if err != nil {
			return managedError(err)
		}
	}
	return nil
}

// discardVault deletes the older version's vault once no profile needs it. It
// is how a login that could not be moved is deleted: only its own engine could
// take a single one out.
func (a *App) discardVault(ctx context.Context, c *galleton.Client, dir string) error {
	err := a.vaultUnused(ctx, c)
	if err == nil {
		err = a.closeVault(ctx, dir, func(context.Context) error { return nil })
	}
	if err != nil {
		return fmt.Errorf("the login is no longer used here, but it is still saved in %s, which could not be deleted yet: %w", dir, err)
	}
	return nil
}

// closeVault stops the older version's service and engine, and deletes its
// directory after empty has saved what is worth keeping.
func (a *App) closeVault(ctx context.Context, dir string, empty func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := a.removeOldService(ctx, dir); err != nil {
		return err
	}
	// The older version starts its engine only under this lock.
	startup, err := filelock.Acquire(ctx, filepath.Join(dir, "startup.lock"))
	if err != nil {
		return err
	}
	defer func() { filelock.Release(startup) }()
	if a.privateVault() == "" {
		return nil // another command moved it meanwhile
	}
	// While its engine runs, a process of the older version holds this one.
	host, free, err := filelock.Try(filepath.Join(dir, "host.lock"))
	if err != nil {
		return err
	}
	if !free {
		raw, err := os.ReadFile(filepath.Join(dir, "endpoint.json"))
		if err != nil {
			return err
		}
		var endpoint struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(raw, &endpoint); err != nil {
			return err
		}
		old, err := galleton.FromDir(endpoint.URL, dir)
		if err != nil {
			return err
		}
		if err := old.Shutdown(ctx); err != nil {
			return err
		}
		if host, err = filelock.Acquire(ctx, filepath.Join(dir, "host.lock")); err != nil {
			return err
		}
	}
	filelock.Release(host)
	if err := empty(ctx); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "master.key")); err != nil {
		return err
	}
	// Windows does not delete a file that is open.
	err = filelock.Release(startup)
	startup = nil
	return errors.Join(err, os.RemoveAll(dir))
}

// removeOldService removes the systemd unit that kept the older version's
// engine running.
func (a *App) removeOldService(ctx context.Context, dir string) error {
	if dir == "" || runtime.GOOS != "linux" {
		return nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(config.UserHome(), ".config")
	}
	sum := sha256.Sum256([]byte(dir))
	unit := fmt.Sprintf("xianyu-session-%x.service", sum[:4])
	path := filepath.Join(base, "systemd", "user", unit)
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	// Without a systemd to reach, the unit does not run either.
	_ = exec.CommandContext(ctx, "systemctl", "--user", "disable", "--now", unit).Run()
	if err := os.Remove(path); err != nil {
		return err
	}
	_ = exec.CommandContext(ctx, "systemctl", "--user", "daemon-reload").Run()
	fmt.Fprintln(a.Stderr, "xianyu: the previous version's renewal service was removed. Run `xianyu auth service enable` for the new one")
	return nil
}
