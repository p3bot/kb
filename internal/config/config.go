// Package config is kb's own config: the settings of the whole machine in
// config.cue, how they map to docstore's, and the changes kb config makes to them.
// What this machine keeps for one store is docstore's.
package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/p3bot/x/clikit/atomicfile"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/filelock"
	"github.com/p3bot/x/clikit/xdg"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"
)

const commitPrefix = "kb: "

// The defaults as kb prints them. duration.Format writes 24h as 1d.
const (
	defaultSyncTTL        = "5m"
	defaultLockAgeWarning = "24h"
)

// Config is the settings saved on this machine.
type Config struct{ source source }

// Text returns the config file as it is, or nothing when there is none.
func (c Config) Text() []byte { return c.source.text }

// Settings returns the docstore settings that c decides. An unset one is left to
// docstore's default.
func (c Config) Settings() docstore.Settings {
	return docstore.Settings{
		SyncTTL:        c.age(SyncTTL),
		Identity:       gitcli.Identity{Name: c.Get(AuthorName), Email: c.Get(AuthorEmail)},
		LockAgeWarning: c.age(LockAgeWarning),
		CommitPrefix:   commitPrefix,
	}
}

func (c Config) age(f Field) *time.Duration {
	v, ok := c.source.settings[f]
	if !ok {
		return nil
	}
	return &v.Age
}

// Get returns the saved value of f, or "" when none is.
func (c Config) Get(f Field) string { return c.source.settings[f].Text }

// GlobalIdentity reads the identity of the user's global git config.
type GlobalIdentity func(context.Context) (gitcli.Identity, error)

// InForce returns the value of f that applies to the whole machine: the saved
// one, or else the default. It reads the git identity only when that is the
// default.
func (c Config) InForce(ctx context.Context, f Field, git GlobalIdentity) (string, error) {
	if saved := c.Get(f); saved != "" {
		return saved, nil
	}
	switch f {
	case SyncTTL:
		return defaultSyncTTL, nil
	case LockAgeWarning:
		return defaultLockAgeWarning, nil
	case AuthorName, AuthorEmail:
	}
	id, err := git(ctx)
	if err != nil {
		return "", err
	}
	if f == AuthorName {
		return id.Name, nil
	}
	return id.Email, nil
}

// File is where the config is kept.
type File struct {
	Path string
	// Lock is the file that serialises changes to the config.
	Lock string
}

// Load reads the config. A missing file is an empty config, and one that is not
// valid is CONFIG_INVALID.
func (f File) Load() (Config, error) {
	text, err := os.ReadFile(f.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fault.CodeConfigInvalid.New(fmt.Sprintf("cannot read the config: %v", err),
			"make "+f.Path+" a file this user can read").WithCause(err)
	}
	s, err := decode(f.Path, text)
	if errors.Is(err, errStoreSettings) {
		return Config{}, fault.CodeConfigInvalid.New(fmt.Sprintf("the config is not valid: %v", err),
			"remove the stores field from "+f.Path+", and save each setting that was in it again with kb config set stores.<name>.<setting> <value>, once that store is registered").WithCause(err)
	}
	if err != nil {
		return Config{}, fault.CodeConfigInvalid.New(fmt.Sprintf("the config is not valid: %v", err),
			"correct "+f.Path+", or restore it from a backup").WithCause(err)
	}
	return Config{source: s}, nil
}

// Change is what Set or Unset did.
type Change struct {
	// Value is the new value, or after Unset the one that now applies.
	Value string
	// Previous is the value that was saved, or "" when none was.
	Previous string
}

// Set saves text as the value of field. A Change returned with an error has taken
// effect; every other failure leaves the config unchanged.
func (f File) Set(ctx context.Context, field Field, text string) (*Change, error) {
	v, err := field.Parse(string(field), text)
	if err != nil {
		return nil, err
	}
	return f.update(ctx, func(before Config) (source, *Change, error) {
		after, err := before.source.with(field, v)
		return after, &Change{Value: text, Previous: before.Get(field)}, err
	})
}

// Unset removes the saved value of field, if any. It reads the git identity
// before it changes anything, and only when that is the value that then applies.
// Its Change and error are as Set's.
func (f File) Unset(ctx context.Context, field Field, git GlobalIdentity) (*Change, error) {
	return f.update(ctx, func(before Config) (source, *Change, error) {
		after, err := before.source.without(field)
		if err != nil {
			return source{}, nil, err
		}
		now, err := Config{source: after}.InForce(ctx, field, git)
		return after, &Change{Value: now, Previous: before.Get(field)}, err
	})
}

// update replaces the config with what edit makes of it, as one step under the
// lock.
func (f File) update(ctx context.Context, edit func(Config) (source, *Change, error)) (_ *Change, err error) {
	if err := xdg.Ensure(filepath.Dir(f.Lock)); err != nil {
		return nil, f.errWrite(err)
	}
	lock, err := filelock.Acquire(ctx, f.Lock)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, f.errWrite(err)
	}
	defer func() { err = errors.Join(err, lock.Release()) }()

	before, err := f.Load()
	if err != nil {
		return nil, err
	}
	after, change, err := edit(before)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(before.source.text, after.text) {
		return change, nil
	}
	if err := xdg.Ensure(filepath.Dir(f.Path)); err != nil {
		return nil, f.errWrite(err)
	}
	mode, err := f.mode()
	if err != nil {
		return nil, f.errWrite(err)
	}
	err = atomicfile.Write(f.Path, after.text, mode)
	if errors.Is(err, atomicfile.ErrNotDurable) {
		return change, fault.CodeUnknown.New(fmt.Sprintf("the config is saved, but a crash could undo it: %v", err),
			"check the disk that holds "+f.Path).WithCause(err)
	}
	if err != nil {
		return nil, f.errWrite(err)
	}
	return change, nil
}

// mode returns the permissions the file has, or a new file's when there is none.
func (f File) mode() (fs.FileMode, error) {
	info, err := os.Stat(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0o600, nil
	}
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

func (f File) errWrite(cause error) error {
	return fault.CodeUnknown.New(fmt.Sprintf("cannot save the config: %v", cause),
		"make sure this user can write "+f.Path+" and "+f.Lock+", then run the command again").WithCause(cause)
}
