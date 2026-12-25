package cli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"

	"github.com/p3bot/kb/internal/config"
	"github.com/p3bot/kb/internal/render"
)

const configLong = `Read and change kb's settings on this machine, kept in config.cue in kb's
config directory.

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
                              machine; default false`

func (a *app) newConfigCmd() *cobra.Command {
	cmd := group("config", "Read and change this machine's settings", `  kb config get
  kb config set author.name "Ada Lovelace"
  kb config set stores.acme.sync-ttl 1m`,
		&cobra.Command{
			Use:   "get [<key>]",
			Short: "Print a saved setting, or the whole config",
			Long: `Print the saved value of a key, or an empty line when none is saved. With no
key, print the config file.`,
			Example: `  kb config get
  kb config get sync-ttl
  kb config get stores.acme.readonly`,
			Args: arguments(nil, "<key>"),
			RunE: a.run(a.configGet),
		},
		&cobra.Command{
			Use:   "set <key> <value>",
			Short: "Save a setting",
			Long:  `Save a setting and print its new value. The previous value is a notice on stderr.`,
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
		layout, err := docstore.DefaultLayout(a.sys.dirs)
		if err != nil {
			return reply{}, err
		}
		cfg, err := a.loadConfig(configFile(layout))
		if err != nil {
			return reply{}, err
		}
		return reply{out: render.Raw(cfg.Text())}, nil
	}
	s, err := a.setting(ctx, args[0])
	if err != nil {
		return reply{}, err
	}
	return reply{out: render.Value(s.config.Get(s.key, s.stores))}, nil
}

func (a *app) configSet(ctx context.Context, args []string) (reply, error) {
	s, err := a.setting(ctx, args[0])
	if err != nil {
		return reply{}, err
	}
	change, err := s.file.Set(ctx, s.key, args[1], s.stores)
	if change == nil {
		return reply{}, err
	}
	return a.changed(*change, s.key), err
}

func (a *app) configUnset(ctx context.Context, args []string) (reply, error) {
	s, err := a.setting(ctx, args[0])
	if err != nil {
		return reply{}, err
	}
	change, err := s.file.Unset(ctx, s.key, s.stores, a.globalIdentity)
	if change == nil {
		return reply{}, err
	}
	// An unset leaves nothing saved, so it never says where the key is saved.
	return a.changed(*change, change.Key), err
}

// setting is a key a user gave, with what it takes to read or change it.
type setting struct {
	key    config.Key
	file   config.File
	config config.Config
	// stores is every registered store, or nil for a key of the machine.
	stores []docstore.Store
}

func (a *app) setting(ctx context.Context, given string) (setting, error) {
	key, err := config.ParseKey(given)
	if err != nil {
		return setting{}, err
	}
	layout, err := docstore.DefaultLayout(a.sys.dirs)
	if err != nil {
		return setting{}, err
	}
	s := setting{key: key, file: configFile(layout)}
	if s.config, err = a.loadConfig(s.file); err != nil {
		return setting{}, err
	}
	if key.Store == "" {
		// Such a key works even beside a registry that cannot be read.
		return s, nil
	}
	opened, err := a.open(layout, s.config.Settings())
	if err != nil {
		return setting{}, err
	}
	if s.stores, err = registered(ctx, opened); err != nil {
		return setting{}, err
	}
	return s, nil
}

func (a *app) loadConfig(file config.File) (config.Config, error) {
	cfg, err := file.Load()
	a.log.Debug("config read", "file", file.Path, "valid", err == nil)
	return cfg, err
}

// changed is the reply for a change to the key given.
func (a *app) changed(c config.Change, given config.Key) reply {
	a.log.Debug("config key resolved", "given", given.String(), "saved", c.Key.String())
	var notices []render.Notice
	if c.Previous == "" {
		notices = append(notices, render.Noticef(render.TokenSettings, "%s had no value", c.Key))
	} else {
		notices = append(notices, render.Noticef(render.TokenSettings, "%s was %s", c.Key, c.Previous))
	}
	if given != c.Key {
		notices = append(notices, render.Noticef(render.TokenSettings, "%s saved as %s", given, c.Key))
	}
	if c.Shared != nil {
		notices = append(notices, render.Noticef(render.TokenSettings, "%s still applies %s", c.Shared.Key, c.Shared.Value))
	}
	if c.Unregistered {
		notices = append(notices, render.Noticef(render.TokenSettings, "no store is registered as %s; no registered store changes", c.Key.Store))
	}
	return reply{out: render.Value(c.Value), notices: notices}
}

func (a *app) globalIdentity(ctx context.Context) (gitcli.Identity, error) {
	git, err := gitcli.New(gitcli.Options{Env: a.sys.host.GitEnv(), Trace: a.trace().Git()})
	if err != nil {
		return gitcli.Identity{}, err
	}
	return git.GlobalIdentity(ctx)
}
