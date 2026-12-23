package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/atomicfile"
	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"
)

func TestSettings(t *testing.T) {
	t.Parallel()
	s, err := decode("config.cue", []byte(full))
	if err != nil {
		t.Fatal(err)
	}
	got := Config{source: s}.Settings()
	if got.CommitPrefix != "kb: " {
		t.Errorf("commit prefix = %q", got.CommitPrefix)
	}
	if want := (gitcli.Identity{Name: "Grant", Email: "grant@example.com"}); got.Identity != want {
		t.Errorf("identity = %v, want %v", got.Identity, want)
	}
	if got.SyncTTL == nil || *got.SyncTTL != 10*time.Minute {
		t.Errorf("sync TTL = %v, want 10m", got.SyncTTL)
	}
	if got.LockAgeWarning == nil || *got.LockAgeWarning != 0 {
		t.Errorf("lock age warning = %v, want a zero that is set", got.LockAgeWarning)
	}
	acme := got.Stores["acme"]
	if acme.SyncTTL == nil || *acme.SyncTTL != time.Hour || acme.Identity != (gitcli.Identity{Email: "grant@acme.example"}) || !acme.ReadOnly {
		t.Errorf("acme = %+v", acme)
	}

	unset := Config{}.Settings()
	if unset.SyncTTL != nil || unset.LockAgeWarning != nil {
		t.Errorf("unset durations = %v and %v, want nil", unset.SyncTTL, unset.LockAgeWarning)
	}
}

func TestDefaultsAreDocstores(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]time.Duration{
		defaultSyncTTL:        docstore.DefaultSyncTTL,
		defaultLockAgeWarning: docstore.DefaultLockAgeWarning,
	} {
		if got, err := duration.Parse(text); err != nil || got != want {
			t.Errorf("%s = %v, %v, want %v", text, got, err, want)
		}
	}
}

func testFile(t *testing.T, text string) File {
	t.Helper()
	dir := t.TempDir()
	f := File{Path: filepath.Join(dir, "config.cue"), Lock: filepath.Join(dir, "config.lock")}
	if err := os.WriteFile(f.Path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func fileText(t *testing.T, f File) string {
	t.Helper()
	text, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func noGit(t *testing.T) GlobalIdentity {
	return func(context.Context) (gitcli.Identity, error) {
		t.Error("the git identity was read, and the default does not need it")
		return gitcli.Identity{}, nil
	}
}

func TestSetKeepsMode(t *testing.T) {
	t.Parallel()
	f := testFile(t, "")
	if _, err := f.Set(context.Background(), Key{Field: SyncTTL}, "1m", nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want the 0644 it had", info.Mode().Perm())
	}
}

func TestMode(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if mode, err := (File{Path: filepath.Join(dir, "config.cue")}).mode(); err != nil || mode != 0o600 {
		t.Errorf("mode of a new file = %v, %v, want 0600", mode, err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if mode, err := (File{Path: filepath.Join(file, "config.cue")}).mode(); err == nil {
		t.Errorf("mode of a path that cannot be checked = %v, want an error", mode)
	}
}

func TestSetReportsAFailedWrite(t *testing.T) {
	t.Parallel()
	f := File{Path: filepath.Join(t.TempDir(), "file", "config.cue"), Lock: filepath.Join(t.TempDir(), "config.lock")}
	if err := os.WriteFile(filepath.Dir(f.Path), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	change, err := f.Set(context.Background(), Key{Field: SyncTTL}, "1m", nil)
	if change != nil {
		t.Errorf("change = %+v, want none", change)
	}
	if p := fault.Payload(err); p == nil || p.Message == "" || p.Fix == "" {
		t.Errorf("payload = %+v, want a message and a fix", p)
	}
}

// A directory that cannot be listed cannot be synced after the rename.
func TestSetReportsASaveThatMayNotLast(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can open any directory")
	}
	dir := filepath.Join(t.TempDir(), "config")
	if err := os.Mkdir(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Error(err)
		}
	})
	f := File{Path: filepath.Join(dir, "config.cue"), Lock: filepath.Join(t.TempDir(), "config.lock")}
	change, err := f.Set(context.Background(), Key{Field: SyncTTL}, "1m", nil)
	if !errors.Is(err, atomicfile.ErrNotDurable) {
		t.Fatalf("error = %v, want one that is ErrNotDurable", err)
	}
	if p := fault.Payload(err); p.Message == "" || p.Fix == "" {
		t.Errorf("payload = %+v, want a message and a fix", p)
	}
	if change == nil || change.Value != "1m" {
		t.Errorf("change = %+v, want the one that took effect", change)
	}
	if got, want := fileText(t, f), "\"sync-ttl\": \"1m\"\n"; got != want {
		t.Errorf("config = %q, want %q", got, want)
	}
}

func TestUnsetReadsGitOnlyWhenNeeded(t *testing.T) {
	t.Parallel()
	acme := []docstore.Store{{Key: "acme-1", Name: "acme", AddressName: "acme"}}
	machine := "author: name: \"Machine\"\n"
	f := testFile(t, machine+"stores: acme: author: name: \"Acme\"\n")
	change, err := f.Unset(context.Background(), Key{Store: "acme", Field: AuthorName}, acme, noGit(t))
	if err != nil {
		t.Fatal(err)
	}
	if change.Value != "Machine" || change.Previous != "Acme" {
		t.Errorf("change = %+v", change)
	}

	cause := errors.New("git is broken")
	broken := func(context.Context) (gitcli.Identity, error) { return gitcli.Identity{}, cause }
	change, err = f.Unset(context.Background(), Key{Field: AuthorName}, nil, broken)
	if change != nil || !errors.Is(err, cause) {
		t.Errorf("change = %v, error = %v, want only git's error", change, err)
	}
	if got := fileText(t, f); got != machine {
		t.Errorf("config = %q, want it unchanged", got)
	}
}
