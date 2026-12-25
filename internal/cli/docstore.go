package cli

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/githost"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/config"
)

// vocabulary is the kb commands that docstore names in the fix of an error. Only
// a command that exists may be in it.
func vocabulary() docstore.Vocabulary {
	command := func(words ...string) gitlock.Template {
		return gitlock.Template{Words: append([]string{"kb"}, words...)}
	}
	forced := func(words ...string) gitlock.Template {
		t := command(words...)
		t.Flags = []string{"--force"}
		return t
	}
	return docstore.Vocabulary{
		Get:             command("get"),
		Search:          command("search"),
		List:            command("list"),
		Checkouts:       command("checkout"),
		Checkout:        command("checkout"),
		Checkin:         command("checkin"),
		Discard:         command("discard"),
		Diff:            command("diff"),
		LockRelease:     forced("lock", "release"),
		MetaGet:         command("meta", "get"),
		MetaSet:         command("meta", "set"),
		MetaRemove:      command("meta", "remove"),
		Order:           command("order"),
		Move:            command("move"),
		Delete:          forced("delete"),
		ConfigCheckout:  command("store", "config", "checkout"),
		StoreInit:       command("store", "init", "--local"),
		StoreInitHosted: command("store", "init"),
		StoreRegister:   command("store", "register"),
		StoreForget:     command("store", "forget"),
		StoreAlias:      command("store", "alias"),
		StoreList:       command("store", "list"),
		Sync:            command("sync"),
		Reindex:         command("reindex"),
		ConfigSet:       command("config", "set"),
		AliasFlag:       "--alias",
		AttachNameFlag:  "--name",
	}
}

func configFile(l docstore.Layout) config.File {
	return config.File{
		Path: filepath.Join(l.Config, "config.cue"),
		Lock: filepath.Join(l.State, "config.lock"),
	}
}

// openStores returns this machine's stores, and the config they are opened with.
func (a *app) openStores() (config.Config, stores, error) {
	layout, err := docstore.DefaultLayout(a.sys.dirs)
	if err != nil {
		return config.Config{}, nil, err
	}
	cfg, err := a.loadConfig(configFile(layout))
	if err != nil {
		return config.Config{}, nil, err
	}
	opened, err := a.open(layout, cfg.Settings())
	return cfg, opened, err
}

// registered returns every registered store.
func registered(ctx context.Context, opened stores) ([]docstore.Store, error) {
	listed, err := opened.ListStores(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]docstore.Store, len(listed))
	for i, st := range listed {
		out[i] = st.Store
	}
	return out, nil
}

// open returns the stores of l under settings.
func (a *app) open(l docstore.Layout, settings docstore.Settings) (stores, error) {
	settings.Vocabulary = vocabulary()
	host, err := a.sys.hostname()
	if err != nil {
		// docstore refuses an operation that needs the name.
		a.log.Debug("the host name is unknown", "error", err)
	}
	return a.sys.openStores(docstore.Options{
		Layout:   l,
		Settings: settings,
		Git:      a.sys.host.GitEnv(),
		GitHost:  a.sys.host,
		Trace:    a.trace(),
		Host:     host,
		PID:      a.sys.pid,
	})
}

// trace returns the hook that logs every git run and host request, lock writes
// included, or nil without --debug. x has redacted the credentials in an event.
func (a *app) trace() githost.Trace {
	if !a.debug {
		return nil
	}
	return func(e githost.Event) {
		attrs := []any{slog.Duration("duration", e.Duration)}
		if e.Git != nil {
			attrs = append(attrs,
				slog.String("args", strings.Join(e.Git.Args, " ")),
				slog.String("dir", e.Git.Dir),
				slog.Int("exit", e.Git.ExitCode))
		}
		a.log.Debug(e.Name, attrs...)
	}
}
