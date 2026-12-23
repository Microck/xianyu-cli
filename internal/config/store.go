package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Microck/xianyu-cli/internal/filelock"
)

// lockWait bounds how long a store transaction waits for another process. The
// work inside the lock is a file read, a marshal and a rename; no network call
// ever runs there.
const lockWait = 30 * time.Second

// Store is the one owner of credentials.toml. A command must never save the
// snapshot it read at startup: another process may have added a profile since,
// and the write would drop it. Every change goes through a locked
// read-modify-rename here, and an unchanged result is not written at all.
type Store struct {
	// Path is credentials.toml.
	Path string
}

// Login points profile at a new session, queues the sessions that login
// replaces for deletion, and returns what it left on disk. The queue is
// appended under the same lock, so a concurrent logout's ids survive.
func (s Store) Login(ctx context.Context, profile string, session Session, replaced []string) (Credentials, error) {
	return s.update(ctx, func(c *Credentials) error {
		session.Replaced = append([]string(nil), session.Replaced...)
		// A session that an earlier login replaced may still wait for deletion.
		for _, id := range slices.Concat(c.Profiles[profile].Replaced, replaced) {
			if id != "" && id != session.GalletonID && !slices.Contains(session.Replaced, id) {
				session.Replaced = append(session.Replaced, id)
			}
		}
		c.Profiles[profile] = session
		return nil
	})
}

// Drop removes a profile and queues its sessions for deletion, returning the
// queue as it now stands. The file is written first, so it never names a
// session the engine has already deleted.
func (s Store) Drop(ctx context.Context, profile string) (Credentials, error) {
	return s.update(ctx, func(c *Credentials) error {
		entry, ok := c.Profiles[profile]
		if !ok {
			return nil
		}
		for _, id := range append(append([]string{}, entry.Replaced...), entry.GalletonID) {
			if id != "" && !slices.Contains(c.Forget, id) {
				c.Forget = append(c.Forget, id)
			}
		}
		delete(c.Profiles, profile)
		return nil
	})
}

// Acknowledge drops deleted session ids from both queues: the pending list, and
// the per-profile replaced list the profile on disk still names. Entries are
// removed by id, never by rewriting a snapshot, so a concurrent write survives.
func (s Store) Acknowledge(ctx context.Context, ids []string) (Credentials, error) {
	if len(ids) == 0 {
		creds, err := LoadCredentials(s.Path)
		return creds, err
	}
	return s.update(ctx, func(c *Credentials) error {
		c.Forget = slices.DeleteFunc(c.Forget, func(id string) bool { return slices.Contains(ids, id) })
		for name, entry := range c.Profiles {
			kept := slices.DeleteFunc(append([]string(nil), entry.Replaced...), func(id string) bool { return slices.Contains(ids, id) })
			if len(kept) != len(entry.Replaced) {
				entry.Replaced = kept
				c.Profiles[name] = entry
			}
		}
		return nil
	})
}

func (s Store) update(ctx context.Context, fn func(*Credentials) error) (Credentials, error) {
	var out Credentials
	err := locked(ctx, s.Path, 0o600, func(raw []byte) ([]byte, error) {
		creds, err := decodeCredentials(s.Path, raw)
		if err != nil {
			return nil, err
		}
		if err := fn(&creds); err != nil {
			return nil, err
		}
		next, err := encodeCredentials(creds)
		if err != nil || bytes.Equal(raw, next) {
			out = creds
			return nil, err
		}
		out = creds
		return next, nil
	})
	return out, err
}

// ProfileStore is config.toml under the same lock, for the one value written
// outside `config set`: the default profile chosen at first login.
type ProfileStore struct {
	// Path is config.toml.
	Path string
}

// SetDefaultProfile records name when no default is set yet, and reports
// whether the file changed so the caller can tell a first login's selection
// from a no-op. Reading the file under the lock means the check sees a
// `profile use` that landed while the login was running.
func (s ProfileStore) SetDefaultProfile(ctx context.Context, name string) (bool, error) {
	changed := false
	err := locked(ctx, s.Path, 0o644, func(raw []byte) ([]byte, error) {
		cfg, err := decodeConfig(s.Path, raw)
		if err != nil {
			return nil, err
		}
		if cfg.DefaultProfile != "" || name == "" {
			return nil, nil
		}
		cfg.DefaultProfile = name
		changed = true
		return encodeConfig(cfg)
	})
	return changed, err
}

// locked runs read-modify-write on path under its file lock. next returns the
// bytes to write, or nil for no write at all. Everything that can fail happens
// before the rename, so a reported failure never means a published change.
func locked(ctx context.Context, path string, mode os.FileMode, next func([]byte) ([]byte, error)) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	lock, err := filelock.Acquire(ctx, path+".lock")
	if err != nil {
		return err
	}
	defer filelock.Release(lock)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := next(raw)
	if err != nil || out == nil {
		return err
	}
	return WriteAtomic(path, out, mode)
}
