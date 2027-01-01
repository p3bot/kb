package cli

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/p3bot/x/clikit/xdg"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docformat"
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
		ReplaceClone:    command("store", "reclone"),
		Reindex:         command("reindex"),
		ConfigSet:       command("config", "set"),
		KindTools:       kindTools(),
		AliasFlag:       "--alias",
		AttachNameFlag:  "--name",
	}
}

// command is a kb command whose arguments follow words.
func command(words ...string) gitlock.Template {
	return gitlock.Template{Words: append([]string{"kb"}, words...)}
}

// kindTicket is the kind whose tool reads a document with a command that kb can
// name whole.
const kindTicket = "ticket"

// kindTools is the tool for each kind that kb knows of besides its own.
func kindTools() map[string]string { return map[string]string{kindTicket: "tk", "script": "oi"} }

// documentKind is the kind of store that kb works with.
func documentKind() docstore.Kind {
	return docstore.Kind{
		StoreKind:   docformat.StoreKind{Name: "document", Extension: ".md", Syntax: docformat.SyntaxMarkdown},
		NewDocument: titled,
	}
}

// titled is a new document that holds only a heading, from the document's name.
func titled(address docaddress.Address) []byte {
	title := strings.ReplaceAll(path.Base(address.Path()), "-", " ")
	return []byte("# " + strings.ToUpper(title[:1]) + title[1:] + "\n")
}

// otherTool gives the WRONG_KIND error of a command that was given a document the
// command that reads each ticket it names. Any other kind, and an error that names
// no document, keep docstore's words.
func otherTool(err error) error {
	wrong, ok := errors.AsType[*docstore.WrongKindError](err)
	isTicket := func(o docstore.OtherKind) bool { return o.Kind == kindTicket && o.ID != "" }
	if !ok || !slices.ContainsFunc(wrong.Found, isTicket) {
		return err
	}
	var fixes []string
	for _, found := range wrong.Found {
		role := "the tool for stores of kind " + found.Kind
		if tool := kindTools()[found.Kind]; tool != "" {
			role = tool + ", " + role
		}
		fix := "for store " + found.Store.AddressName + ", use " + role
		if isTicket(found) {
			fix = "run " + gitlock.Template{Words: []string{"tk", "get"}}.Expand(gitlock.Literal(found.ID))
		}
		if !slices.Contains(fixes, fix) {
			fixes = append(fixes, fix)
		}
	}
	return withFix(err, strings.Join(fixes, "; "))
}

// layout is where every tool on this machine keeps its stores.
func (a *app) layout() (docstore.Layout, error) { return docstore.DefaultLayout(a.sys.dirs) }

// configFile is where kb keeps its own settings.
func (a *app) configFile() (config.File, error) {
	dirs, err := xdg.New("kb", a.sys.dirs)
	if err != nil {
		return config.File{}, err
	}
	dir, err := dirs.Config()
	if err != nil {
		return config.File{}, err
	}
	state, err := dirs.State()
	if err != nil {
		return config.File{}, err
	}
	return config.File{Path: filepath.Join(dir, "config.cue"), Lock: filepath.Join(state, "config.lock")}, nil
}

// config reads kb's own settings.
func (a *app) config() (config.File, config.Config, error) {
	file, err := a.configFile()
	if err != nil {
		return config.File{}, config.Config{}, err
	}
	cfg, err := file.Load()
	a.log.Debug("config read", "file", file.Path, "valid", err == nil)
	return file, cfg, err
}

// openStores returns this machine's stores.
func (a *app) openStores() (stores, error) {
	_, cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	return a.open(cfg.Settings(), nil)
}

// registered returns every registered store, of every kind.
func registered(ctx context.Context, opened stores) ([]docstore.Store, error) {
	return registeredWhere(ctx, opened, func(docstore.StoreStatus) bool { return true })
}

// ownStores returns the registered stores that a command on documents covers when
// it names none. One whose kind cannot be read is among them, since it may hold
// documents.
func ownStores(ctx context.Context, opened stores) ([]docstore.Store, error) {
	return registeredWhere(ctx, opened, func(st docstore.StoreStatus) bool {
		return st.KindErr != nil || st.Kind.Name == documentKind().Name
	})
}

func registeredWhere(ctx context.Context, opened stores, take func(docstore.StoreStatus) bool) ([]docstore.Store, error) {
	listed, err := opened.ListStores(ctx)
	if err != nil {
		return nil, err
	}
	var out []docstore.Store
	for _, st := range listed {
		if take(st) {
			out = append(out, st.Store)
		}
	}
	return out, nil
}

// addressed returns the one store that name means as input: an alias, or the name
// that the store's addresses are written with.
func addressed(name string, among []docstore.Store) (docstore.Store, bool) {
	i := slices.IndexFunc(among, func(s docstore.Store) bool {
		return name != "" && (s.Alias == name || s.AddressName == name)
	})
	if i < 0 {
		return docstore.Store{}, false
	}
	return among[i], true
}

// open returns this machine's stores under settings. syncTTL, when not nil, takes
// the place of every sync TTL that is saved.
func (a *app) open(settings docstore.Settings, syncTTL *time.Duration) (stores, error) {
	layout, err := a.layout()
	if err != nil {
		return nil, err
	}
	settings.Vocabulary = vocabulary()
	host, err := a.sys.hostname()
	if err != nil {
		// docstore refuses an operation that needs the name.
		a.log.Debug("the host name is unknown", "error", err)
	}
	return a.sys.openStores(docstore.Options{
		Layout:          layout,
		Settings:        settings,
		OverrideSyncTTL: syncTTL,
		Kind:            documentKind(),
		Git:             a.sys.host.GitEnv(),
		GitHost:         a.sys.host,
		Trace:           a.trace(),
		RateLimitWait:   a.rateLimitWait,
		Host:            host,
		PID:             a.sys.pid,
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
