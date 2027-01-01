package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"

	"github.com/p3bot/kb/internal/config"
	"github.com/p3bot/kb/internal/render"
)

const configLong = `Read and change settings on this machine. Those of the whole machine are kb's own,
kept in config.cue in kb's config directory. Those of one store are kept with the
store, and every tool that shares the store obeys them.

Keys:
  author.name, author.email   the author of every commit; unset uses the global
                              git config
  sync-ttl                    how old a store's clone may be before a read syncs
                              it, such as 10m; default 5m, and 0 always syncs
  lock-age-warning            the age at which a lock or checkout is reported;
                              default 24h, and 0 never reports one
  stores.<name>.<key>         sync-ttl, author.name, or author.email for one
                              store, by its name or alias
  stores.<name>.readonly      true refuses every write to the store from this
                              machine; default false

A store must be registered before a setting can be saved for it. Its settings stay
with it when its alias changes, and kb store forget removes them.`

func (a *app) newConfigCmd() *cobra.Command {
	cmd := group("config", "Read and change this machine's settings", `  kb config get
  kb config set author.name "Ada Lovelace"
  kb config set stores.acme.sync-ttl 1m`,
		&cobra.Command{
			Use:   "get [<key>]",
			Short: "Print a saved setting, or kb's own config",
			Long: `Print the saved value of a key, or an empty line when none is saved. With no
key, print kb's own config file, which has the settings of the whole machine alone.
Read one setting of a store with kb config get stores.<name>.<key>. What applies to
the store, saved or not, is in kb store get <store>.`,
			Example: `  kb config get
  kb config get sync-ttl
  kb config get stores.acme.readonly`,
			Args: arguments(nil, "<key>"),
			RunE: a.run(a.configGet),
		},
		&cobra.Command{
			Use:   "set <key> <value>",
			Short: "Save a setting",
			Long: `Save a setting and print its new value. The previous value is a notice on stderr.
A store must be registered before a setting can be saved for it.`,
			Example: `  kb config set author.email me@example.com
  kb config set lock-age-warning 48h
  kb config set stores.acme.readonly true`,
			Args: arguments([]string{"<key>", "<value>"}),
			RunE: a.run(a.configSet),
		},
		&cobra.Command{
			Use:   "unset <key>",
			Short: "Remove a setting",
			Long: `Remove a setting and print the value that now applies. The previous value is a
notice on stderr.`,
			Example: `  kb config unset sync-ttl
  kb config unset stores.acme.readonly`,
			Args: arguments([]string{"<key>"}),
			RunE: a.run(a.configUnset),
		},
	)
	cmd.Long = configLong
	return cmd
}

func (a *app) configGet(ctx context.Context, args []string) (reply, error) {
	if len(args) == 0 {
		_, cfg, err := a.config()
		if err != nil {
			return reply{}, err
		}
		return reply{out: render.Raw(cfg.Text())}, nil
	}
	key, err := parseKey(args[0])
	if err != nil {
		return reply{}, err
	}
	if key.store == "" {
		_, cfg, err := a.config()
		if err != nil {
			return reply{}, err
		}
		return reply{out: render.Value(cfg.Get(key.field))}, nil
	}
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	saved, err := opened.ReadSettings(ctx, key.store)
	if err != nil {
		return reply{}, err
	}
	return reply{out: render.Value(storeSetting(saved, key.field))}, nil
}

func (a *app) configSet(ctx context.Context, args []string) (reply, error) {
	key, err := parseKey(args[0])
	if err != nil {
		return reply{}, err
	}
	if key.store == "" {
		file, _, err := a.config()
		if err != nil {
			return reply{}, err
		}
		change, err := file.Set(ctx, key.field, args[1])
		if change == nil {
			return reply{}, err
		}
		return changed(key, change.Value, change.Previous), err
	}
	change, err := key.change(args[1])
	if err != nil {
		return reply{}, err
	}
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	done, err := resultOrNone(opened.ChangeSettings(ctx, key.store, change))
	if done == nil {
		return reply{}, err
	}
	return changed(key, storeSetting(done.After, key.field), storeSetting(done.Before, key.field)), err
}

func (a *app) configUnset(ctx context.Context, args []string) (reply, error) {
	key, err := parseKey(args[0])
	if err != nil {
		return reply{}, err
	}
	file, cfg, err := a.config()
	if err != nil {
		return reply{}, err
	}
	if key.store == "" {
		change, err := file.Unset(ctx, key.field, a.globalIdentity)
		if change == nil {
			return reply{}, err
		}
		return changed(key, change.Value, change.Previous), err
	}
	now := "false"
	if key.field != readOnly {
		// A value that cannot be read must stop the command before the change.
		if now, err = cfg.InForce(ctx, key.field, a.globalIdentity); err != nil {
			return reply{}, err
		}
	}
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	done, err := resultOrNone(opened.ChangeSettings(ctx, key.store, func(s *docstore.StoreSettings) { clearStoreSetting(s, key.field) }))
	if done == nil {
		return reply{}, err
	}
	return changed(key, now, storeSetting(done.Before, key.field)), err
}

// changed is the reply for a change of key to value.
func changed(key configKey, value, previous string) reply {
	was := "had no value"
	if previous != "" {
		was = "was " + previous
	}
	return reply{out: render.Value(value), notices: []render.Notice{render.Noticef(render.TokenSettings, "%s %s", key, was)}}
}

// readOnly is the one setting of a store that the whole machine does not have.
const readOnly config.Field = "readonly"

func storeFields() []config.Field {
	return []config.Field{config.SyncTTL, config.AuthorName, config.AuthorEmail, readOnly}
}

// configKey names one setting: field for the whole machine when store is empty,
// else for the store of that name or alias.
type configKey struct {
	store string
	field config.Field
}

// String returns the key as a user writes it.
func (k configKey) String() string {
	if k.store == "" {
		return string(k.field)
	}
	return "stores." + k.store + "." + string(k.field)
}

// parseKey returns the key that text names. A key that is not accepted is
// NOT_FOUND, and one with a malformed store name is INVALID_ARGUMENT.
func parseKey(text string) (configKey, error) {
	key, fields := configKey{field: config.Field(text)}, config.Fields()
	if rest, ok := strings.CutPrefix(text, "stores."); ok {
		store, field, _ := strings.Cut(rest, ".")
		key, fields = configKey{store: store, field: config.Field(field)}, storeFields()
	}
	if !slices.Contains(fields, key.field) {
		var accepted []string
		for _, f := range config.Fields() {
			accepted = append(accepted, string(f))
		}
		for _, f := range storeFields() {
			accepted = append(accepted, configKey{store: "<name>", field: f}.String())
		}
		return configKey{}, fault.CodeNotFound.New(fmt.Sprintf("no config key is named %q", text),
			"use one of the accepted keys, with a store's name or alias in place of <name>").WithValidValues(accepted...)
	}
	if strings.HasPrefix(text, "stores.") {
		if err := docaddress.CheckStoreName(key.store); err != nil {
			return configKey{}, fault.CodeInvalidArgument.New(fmt.Sprintf("the store name in %q is not valid: %v", text, err),
				fmt.Sprintf("use lowercase letters and digits in hyphen-separated words, 1 to %d characters", docaddress.StoreNameMax)).WithCause(err)
		}
	}
	return key, nil
}

// change returns what sets the key of a store to the value that text is.
func (k configKey) change(text string) (func(*docstore.StoreSettings), error) {
	if k.field == readOnly {
		if text != "true" && text != "false" {
			return nil, fault.CodeInvalidArgument.New(fmt.Sprintf("invalid value for %s: the value is not true or false", k),
				"give true or false").WithValidValues("true", "false")
		}
		on := text == "true"
		return func(s *docstore.StoreSettings) { s.ReadOnly = &on }, nil
	}
	v, err := k.field.Parse(k.String(), text)
	if err != nil {
		return nil, err
	}
	return func(s *docstore.StoreSettings) {
		switch k.field {
		case config.SyncTTL:
			s.SyncTTL = &v.Age
		case config.AuthorName:
			s.Identity.Name = v.Text
		case config.AuthorEmail:
			s.Identity.Email = v.Text
		case config.LockAgeWarning, readOnly:
		}
	}, nil
}

func clearStoreSetting(s *docstore.StoreSettings, f config.Field) {
	switch f {
	case config.SyncTTL:
		s.SyncTTL = nil
	case config.AuthorName:
		s.Identity.Name = ""
	case config.AuthorEmail:
		s.Identity.Email = ""
	case readOnly:
		s.ReadOnly = nil
	case config.LockAgeWarning:
	}
}

// storeSetting returns the saved value of f, or "" when none is.
func storeSetting(s docstore.StoreSettings, f config.Field) string {
	switch {
	case f == config.SyncTTL && s.SyncTTL != nil:
		return duration.Format(*s.SyncTTL)
	case f == config.AuthorName:
		return s.Identity.Name
	case f == config.AuthorEmail:
		return s.Identity.Email
	case f == readOnly && s.ReadOnly != nil:
		return strconv.FormatBool(*s.ReadOnly)
	}
	return ""
}

func (a *app) globalIdentity(ctx context.Context) (gitcli.Identity, error) {
	git, err := gitcli.New(gitcli.Options{Env: a.sys.host.GitEnv(), Trace: a.trace().Git()})
	if err != nil {
		return gitcli.Identity{}, err
	}
	return git.GlobalIdentity(ctx)
}
