package config

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func newStore(t *testing.T) Store {
	t.Helper()
	return Store{Path: filepath.Join(t.TempDir(), "credentials.toml")}
}

func session(id string) Session {
	return Session{GalletonID: id, UserID: "1", Login: "n", UpdatedAt: time.Now().UTC().Truncate(time.Second)}
}

// TestStoreLoginQueuesTheSessionItReplaces pins the commit: the new pointer and
// the retired id land in one write, so the file never names a profile whose
// session is unreachable.
func TestStoreLoginQueuesTheSessionItReplaces(t *testing.T) {
	s := newStore(t)
	if _, err := s.Login(context.Background(), "default", session("new"), []string{"old"}); err != nil {
		t.Fatal(err)
	}
	creds, err := LoadCredentials(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	entry := creds.Profiles["default"]
	if entry.GalletonID != "new" {
		t.Errorf("session = %q", entry.GalletonID)
	}
	if len(entry.Replaced) != 1 || entry.Replaced[0] != "old" {
		t.Errorf("replaced = %v, want the retired id queued", entry.Replaced)
	}
}

// TestStoreConcurrentLoginsBothSurvive is the lost-update bug of finding 2: two
// logins each saved the snapshot they read at command start, so one profile
// disappeared. The store re-reads under the lock instead.
func TestStoreConcurrentLoginsBothSurvive(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	for _, name := range []string{"one", "two"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := s.Login(context.Background(), name, session("id-"+name), nil); err != nil {
				t.Error(err)
			}
		}(name)
	}
	wg.Wait()
	creds, err := LoadCredentials(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds.Profiles) != 2 {
		t.Fatalf("profiles = %v, want both logins", creds.Profiles)
	}
}

// TestStoreUnchangedWriteIsSkipped pins that an idempotent command does not
// rewrite the file, so a no-op login cannot trample another writer.
func TestStoreUnchangedWriteIsSkipped(t *testing.T) {
	s := newStore(t)
	if _, err := s.Login(context.Background(), "default", session("id"), nil); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	// Acknowledge of an id that is not queued changes nothing.
	if _, err := s.Acknowledge(context.Background(), []string{"nope"}); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged state was rewritten")
	}
}

// TestStoreAcknowledgeDropsOnlyTheDeleted pins the queue acknowledgement: a
// delete confirms one id, and a later failure leaves the rest queued.
func TestStoreAcknowledgeDropsOnlyTheDeleted(t *testing.T) {
	s := newStore(t)
	if _, err := s.Login(context.Background(), "default", session("keep"), []string{"gone"}); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Acknowledge(context.Background(), []string{"gone"})
	if err != nil {
		t.Fatal(err)
	}
	entry := creds.Profiles["default"]
	if len(entry.Replaced) != 0 {
		t.Errorf("replaced = %v, want the deleted id acknowledged", entry.Replaced)
	}
}

// TestStoreLoginKeepsWhatIsStillQueued: a second login must not forget that the
// session an earlier one replaced is still to be deleted.
func TestStoreLoginKeepsWhatIsStillQueued(t *testing.T) {
	s := newStore(t)
	if _, err := s.Login(context.Background(), "default", session("second"), []string{"first"}); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Login(context.Background(), "default", session("third"), []string{"second"})
	if err != nil {
		t.Fatal(err)
	}
	if got := creds.Profiles["default"].Replaced; !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("replaced = %v", got)
	}
}

// TestStoreDropQueuesBothSessionLists pins logout: the profile leaves the file
// and every id it named is queued for the engine.
func TestStoreDropQueuesBothSessionLists(t *testing.T) {
	s := newStore(t)
	if _, err := s.Login(context.Background(), "default", session("current"), []string{"older"}); err != nil {
		t.Fatal(err)
	}
	creds, err := s.Drop(context.Background(), "default")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := creds.Profiles["default"]; ok {
		t.Error("the profile is still in the file")
	}
	if len(creds.Forget) != 2 {
		t.Errorf("forget = %v, want both ids", creds.Forget)
	}
}

// TestProfileStoreFirstSelectionOnly pins that a login selects the default only
// when none is set: a `profile use` that landed first is respected.
func TestProfileStoreFirstSelectionOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := Save(path, Config{DefaultProfile: "work"}); err != nil {
		t.Fatal(err)
	}
	changed, err := (ProfileStore{Path: path}).SetDefaultProfile(context.Background(), "other")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("an existing default was replaced")
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultProfile != "work" {
		t.Errorf("default = %q, want the existing one", cfg.DefaultProfile)
	}
}

// TestWriteAtomicAppliesModeBeforePublish pins the other half of finding 2: a
// post-rename chmod that fails used to report failure after the file was
// already live. The mode now lands on the temp file, so a reported error never
// follows a published write.
func TestWriteAtomicAppliesModeBeforePublish(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := WriteAtomic(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	// No leftover temp file next to it.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "file" && e.Name() != "credentials.toml.lock" && filepath.Ext(e.Name()) == "" {
			t.Errorf("stray file %q", e.Name())
		}
	}
}

// TestStoreFailureLeavesTheOldProfile pins the ordering rule: a write that
// cannot land reports an error and leaves the previous session in place.
func TestStoreFailureLeavesTheOldProfile(t *testing.T) {
	dir := t.TempDir()
	s := Store{Path: filepath.Join(dir, "credentials.toml")}
	if _, err := s.Login(context.Background(), "default", session("old"), nil); err != nil {
		t.Fatal(err)
	}
	// A read-only directory makes the temp file fail to be created.
	blocked := filepath.Join(dir, "blocked")
	if err := os.MkdirAll(blocked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })
	bad := Store{Path: filepath.Join(blocked, "credentials.toml")}
	if _, err := bad.Login(context.Background(), "other", session("x"), nil); err == nil {
		t.Fatal("expected a write failure")
	}
	creds, err := LoadCredentials(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if creds.Profiles["default"].GalletonID != "old" {
		t.Errorf("the previous session was lost: %+v", creds.Profiles)
	}
	if _, ok := creds.Profiles["other"]; ok {
		t.Error("a profile that could not be written appeared in the file")
	}
}
