// Package config is kb's machine-local config: the settings of config.cue, how
// they map to docstore's, and the changes kb config makes to them.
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
	s := c.source
	out := docstore.Settings{
		SyncTTL:        s.age(Key{Field: SyncTTL}),
		Identity:       s.identity(""),
		LockAgeWarning: s.age(Key{Field: LockAgeWarning}),
		CommitPrefix:   commitPrefix,
		Stores:         map[string]docstore.StoreSettings{},
	}
	for key := range s.settings {
		if key.Store == "" {
			continue
		}
		out.Stores[key.Store] = docstore.StoreSettings{
			SyncTTL:  s.age(Key{Store: key.Store, Field: SyncTTL}),
			Identity: s.identity(key.Store),
			ReadOnly: s.settings[Key{Store: key.Store, Field: ReadOnly}].on,
		}
	}
	return out
}

func (s source) age(key Key) *time.Duration {
	v, ok := s.settings[key]
	if !ok {
		return nil
	}
	return &v.age
}

func (s source) identity(store string) gitcli.Identity {
	return gitcli.Identity{
		Name:  s.settings[Key{Store: store, Field: AuthorName}].text,
		Email: s.settings[Key{Store: store, Field: AuthorEmail}].text,
	}
}

// Get returns the saved value of key, or "" when none is. For a key that
// addresses one of stores it is the value docstore applies to that store.
func (c Config) Get(key Key, stores []docstore.Store) string {
	_, text := c.source.inForce(resolve(key, stores).applied)
	return text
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
	if err != nil {
		return Config{}, fault.CodeConfigInvalid.New(fmt.Sprintf("the config is not valid: %v", err),
			"correct "+f.Path+", or restore it from a backup").WithCause(err)
	}
	return Config{source: s}, nil
}

// Change is what Set or Unset did.
type Change struct {
	// Key is the key the setting is saved under.
	Key Key
	// Value is the new value, or after Unset the one that now applies.
	Value string
	// Previous is the value that was saved, or "" when none was.
	Previous string
	// Shared is another saved setting that still decides the value in force, or
	// nil. It is under a name the store shares, so it can govern other stores.
	Shared *Setting
	// Unregistered reports that Set saved a key under a name that no registered
	// store has, so the setting changes none of them.
	Unregistered bool
}

// Setting is a key and its saved value.
type Setting struct {
	Key   Key
	Value string
}

// Set saves text as the value of key. A Change returned with an error has taken
// effect; every other failure leaves the config unchanged.
func (f File) Set(ctx context.Context, key Key, text string, stores []docstore.Store) (*Change, error) {
	v, err := parseValue(key.Field, text)
	if err != nil {
		return nil, errValue(key, err)
	}
	if err := checkAddressable(key, stores); err != nil {
		return nil, err
	}
	t := resolve(key, stores)
	return f.update(ctx, func(before source) (source, *Change, error) {
		after, err := before.with(t.saved, v)
		if err != nil {
			return source{}, nil, err
		}
		for _, k := range t.owned {
			if k == t.saved {
				continue
			}
			if after, err = after.without(k); err != nil {
				return source{}, nil, err
			}
		}
		_, previous := before.inForce(t.owned)
		change := &Change{Key: t.saved, Value: text, Previous: previous, Unregistered: unregistered(key, stores)}
		if k, still := after.inForce(t.applied); k != t.saved {
			change.Shared = &Setting{Key: k, Value: still}
		}
		return after, change, nil
	})
}

// GlobalIdentity reads the identity of the user's global git config.
type GlobalIdentity func(context.Context) (gitcli.Identity, error)

// Unset removes the saved value of key, if any. It reads the git identity before
// it changes anything, and only when that is the value that then applies. Its
// Change and error are as Set's.
func (f File) Unset(ctx context.Context, key Key, stores []docstore.Store, git GlobalIdentity) (*Change, error) {
	t := resolve(key, stores)
	return f.update(ctx, func(before source) (source, *Change, error) {
		after := before
		for _, k := range t.owned {
			var err error
			if after, err = after.without(k); err != nil {
				return source{}, nil, err
			}
		}
		_, previous := before.inForce(t.owned)
		change := &Change{Key: t.saved, Previous: previous}
		if k, still := after.inForce(t.applied); still != "" {
			change.Value, change.Shared = still, &Setting{Key: k, Value: still}
			return after, change, nil
		}
		var err error
		change.Value, err = after.fallback(ctx, key.Field, git)
		return after, change, err
	})
}

// fallback returns the value of a field that nothing saved for a store decides.
func (s source) fallback(ctx context.Context, f Field, git GlobalIdentity) (string, error) {
	if machine, ok := s.settings[Key{Field: f}]; ok {
		return machine.text, nil
	}
	switch f {
	case SyncTTL:
		return defaultSyncTTL, nil
	case LockAgeWarning:
		return defaultLockAgeWarning, nil
	case ReadOnly:
		return "false", nil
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

// update replaces the config with what edit makes of it, as one step under the
// lock.
func (f File) update(ctx context.Context, edit func(source) (source, *Change, error)) (_ *Change, err error) {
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
	after, change, err := edit(before.source)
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
