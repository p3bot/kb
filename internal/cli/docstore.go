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
	"github.com/p3bot/kb/internal/render"
)

// vocabulary is the kb commands that docstore names in the fix of an error. Only
// a command that exists may be in it.
func vocabulary() docstore.Vocabulary {
	flagged := func(flag string, words ...string) gitlock.Template {
		t := command(words...)
		t.Flags = []string{flag}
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
		LockRelease:     flagged("--force", "lock", "release"),
		MetaGet:         command("meta", "get"),
		MetaSet:         command("meta", "set"),
		MetaUnset:       command("meta", "unset"),
		MetaRemove:      command("meta", "remove"),
		Order:           flagged("<position>", "order"),
		OrderLast:       flagged("--last", "order"),
		OrderAfter:      command("order", "--after"),
		Move:            command("move"),
		Delete:          flagged("--force", "delete"),
		ConfigCheckout:  command("store", "config", "checkout"),
		StoreInit:       flagged("--local", "store", "init"),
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

// command is a kb command whose arguments follow words.
func command(words ...string) gitlock.Template {
	return gitlock.Template{Words: append([]string{"kb"}, words...)}
}

// layout is where kb keeps its stores and settings on this machine.
func (a *app) layout() (docstore.Layout, error) {
	return docstore.DefaultLayout(a.sys.dirs, "kb")
}

func configFile(l docstore.Layout) config.File {
	return config.File{
		Path: filepath.Join(l.Config, "config.cue"),
		Lock: filepath.Join(l.State, "config.lock"),
	}
}

// openStores returns this machine's stores, and the config they are opened with.
func (a *app) openStores() (config.Config, stores, error) {
	layout, err := a.layout()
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
		Layout:        l,
		Settings:      settings,
		Git:           a.sys.host.GitEnv(),
		GitHost:       a.sys.host,
		Trace:         a.trace(),
		RateLimitWait: a.rateLimitWait,
		Host:          host,
		PID:           a.sys.pid,
	})
}

// rateLimitWait prints the notice of a wait as it starts, not with the reply, so
// that a command that waits does not look hung.
func (a *app) rateLimitWait(w githost.RateLimitWait) {
	a.out.Notice(render.RateLimitWait(w.Duration).String())
}

// trace returns the hook that logs every git run and host request, lock writes
// included, or nil without --debug. x has redacted the credentials in an event.
func (a *app) trace() githost.Trace {
	if !a.debug {
		return nil
	}
	return func(e githost.Event) {
		attrs := []any{slog.Duration("duration", e.Duration)}
		if e.Status != 0 {
			attrs = append(attrs, slog.Int("status", e.Status))
		}
		if e.Git != nil {
			attrs = append(attrs,
				slog.String("args", strings.Join(e.Git.Args, " ")),
				slog.String("dir", e.Git.Dir),
				slog.Int("exit", e.Git.ExitCode))
		}
		a.log.Debug(e.Name, attrs...)
	}
}
