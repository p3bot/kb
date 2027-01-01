package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/githost"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/render"
)

const storeLong = `Create, register, and inspect stores. A store is a directory at the root of a git
repository, which is on GitHub or on this machine only. One on GitHub can hold
several stores.

Each store holds one kind of text, such as document, ticket, or script, and every
tool on this machine shares one list of stores. These commands work on stores of
every kind. kb reads and changes the documents of stores of the kind document alone.

<store> is a store's name, or its alias on this machine. <repo> is
github.com/<owner>/<repo>, or its HTTPS URL.`

func (a *app) newStoreCmd() *cobra.Command {
	storeConfig := group("config", "Read and edit a store's own config", `  kb store config get acme
  kb store config checkout acme`,
		&cobra.Command{
			Use:   "get <store>",
			Short: "Print a store's config.cue",
			Long:  `Print a store's config.cue as committed at the head, valid or not.`,
			Example: `  kb store config get acme
  kb store config get docs`,
			Args: arguments([]string{"<store>"}),
			RunE: a.run(a.storeConfigGet),
		},
		a.newStoreConfigCheckoutCmd(),
	)
	cmd := group("store", "Create, register, and inspect stores", `  kb store register github.com/acme/kb
  kb store list
  kb store get acme`,
		a.newStoreInitCmd(),
		a.newStoreRegisterCmd(),
		a.newStoreListCmd(),
		&cobra.Command{
			Use:   "get <store>",
			Short: "Print what is known of a store",
			Long: `Print a store's names, repository, lock policies, settings on this machine, kind,
and directory, as label-value pairs. An incomplete: notice says that the store's
config.cue cannot be used, and that the policies, and the kind when it cannot be
read either, are then empty because they are not known.`,
			Example: `  kb store get acme
  kb store get docs`,
			Args: arguments([]string{"<store>"}),
			RunE: a.run(a.storeGet),
		},
		a.newStoreAliasCmd(),
		a.newStoreForgetCmd(),
		&cobra.Command{
			Use:   "reclone <store>",
			Short: "Replace a damaged clone of a store on GitHub",
			Long: `Replace the clone of a store's repository with a new one from GitHub, and print
the name that addresses the store. This repairs a clone that is damaged or gone.

Every store of the repository keeps its settings, its alias, and its checkouts. A
store on this machine only is refused, since its repository is the only copy.`,
			Example: `  kb store reclone acme
  kb store reclone docs`,
			Args: arguments([]string{"<store>"}),
			RunE: a.run(a.storeReclone),
		},
		storeConfig,
	)
	cmd.Long = storeLong
	return cmd
}

func (a *app) newStoreInitCmd() *cobra.Command {
	var local bool
	var alias string
	cmd := &cobra.Command{
		Use:   "init <name> (<repo> <dir> | --local)",
		Short: "Create a store",
		Long: `Create a store and print the name that addresses it. The name <name> is the
same on every machine, starts every document address, and never changes.

With <repo> and <dir>, the store is created in that GitHub repository, which must
exist, by pushing one commit to its default branch. <dir> is a new directory at the
root of the repository. Any name can be chosen, such as docs. The repository may be
empty, and can already hold other stores. With --local, the store is created in a
new repository that is on this machine only.

The store holds documents, and starts with the fields status, summary, tags, and related.

A store locks a document while it is edited. In a public repository anyone can
read the locks. To take none, run kb store config checkout <store>, set
policy: default: "optimistic" in the file, and save it with kb checkin <path>.`,
		Example: `  kb store init acme github.com/acme/kb docs
  kb store init scratch --local`,
		Args: func(cmd *cobra.Command, args []string) error {
			return initArguments(cmd, args, local)
		},
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if !local {
				return a.storeInitHosted(ctx, docstore.NewHostedStore{Name: args[0], Repo: args[1], Directory: args[2], Alias: alias})
			}
			if alias != "" {
				return reply{}, fault.CodeInvalidArgument.New("kb store init --local takes no --alias",
					"run kb store init <name> --local, with a name that no registered store has")
			}
			return a.storeInitLocal(ctx, args[0])
		}),
	}
	cmd.Flags().BoolVar(&local, "local", false, "Create the store on this machine only")
	cmd.Flags().StringVar(&alias, "alias", "", "Name for the store on this machine, needed when a registered store has its name")
	return cmd
}

// initArguments checks the positionals of kb store init. docstore refuses an
// empty name too, but its fix cannot show the two forms of the command.
func initArguments(cmd *cobra.Command, args []string, local bool) error {
	const forms = "run kb store init <name> <repo> <dir> for a store on GitHub, where <dir> is a new directory at the root of the repository, or kb store init <name> --local for one on this machine only"
	switch {
	case len(args) > 0 && args[0] == "":
		return fault.CodeInvalidArgument.New("the store's name is empty", forms)
	case len(args) == 0:
		return fault.CodeInputRequired.New("kb store init needs <name>, and <repo> <dir> or --local", forms)
	case local && len(args) > 1:
		return fault.CodeInvalidArgument.New("kb store init --local takes no repository and no directory", forms)
	case local:
		return nil
	case len(args) == 1:
		return fault.CodeInputRequired.New("kb store init needs <name>, and <repo> <dir> or --local; only one argument was given", forms)
	case len(args) == 2:
		return fault.CodeInputRequired.New("kb store init needs <dir>, the store's directory in the repository", forms)
	}
	return arguments([]string{"<name>", "<repo>", "<dir>"})(cmd, args)
}

func (a *app) newStoreRegisterCmd() *cobra.Command {
	var given []string
	cmd := &cobra.Command{
		Use:   "register <repo>",
		Short: "Add the stores of a GitHub repository to this machine",
		Long: `Clone a GitHub repository and add every store it holds, of any kind, to this
machine. Print the name of each of its stores that is then registered, one on each
line. Nothing is written to the repository.

Run it again to add the stores that are new in the repository, and to correct the
directory of one that was moved. That also adds back a store that was forgotten
here. An added: notice names each store added, existing: each that was here before,
and relocated: each whose directory was corrected. A register_failed: line gives
each that could not be added, or that its directory no longer holds, and the
command then fails.

A store needs an alias when a registered store already has its name. Repeat --alias
for more stores. It is ignored for a store that is already registered.`,
		Example: `  kb store register github.com/acme/kb
  kb store register https://github.com/fork/kb --alias acme=fork --alias notes=fork-notes`,
		Args: arguments([]string{"<repo>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			aliases, err := storeAliases(given)
			if err != nil {
				return reply{}, err
			}
			return a.storeRegister(ctx, args[0], aliases)
		}),
	}
	cmd.Flags().StringArrayVar(&given, "alias", nil, "Name for one store on this machine, as <store>=<alias>; repeat it for more")
	return cmd
}

// storeAliases parses the values of --alias for a registration.
func storeAliases(given []string) (map[string]string, error) {
	aliases := map[string]string{}
	for _, text := range given {
		store, alias, ok := strings.Cut(text, "=")
		if !ok || store == "" || alias == "" || strings.Contains(alias, "=") {
			return nil, fault.CodeInvalidArgument.New(fmt.Sprintf("--alias %q does not name a store and its alias", text),
				"give --alias <store>=<alias>, with the store's own name")
		}
		if _, twice := aliases[store]; twice {
			return nil, fault.CodeInvalidArgument.New(fmt.Sprintf("--alias is given twice for store %s", store),
				"give --alias <store>=<alias> once for each store")
		}
		aliases[store] = alias
	}
	return aliases, nil
}

func (a *app) newStoreListCmd() *cobra.Command {
	var fields []string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the registered stores",
		Long: `List the registered stores as tab-separated values with no header:
` + strings.Join(storeColumns, ", ") + `.`,
		Example: `  kb store list
  kb store list --fields name,repo`,
		Args: arguments(nil),
		RunE: a.run(func(ctx context.Context, _ []string) (reply, error) {
			return a.storeList(ctx, fields)
		}),
	}
	cmd.Flags().StringSliceVar(&fields, "fields", nil, "Fields to print, comma-separated")
	return cmd
}

func (a *app) newStoreAliasCmd() *cobra.Command {
	var clearAlias bool
	cmd := &cobra.Command{
		Use:   "alias <store> (<alias> | --clear)",
		Short: "Set or clear a store's alias on this machine",
		Long: `Set, replace, or clear a store's alias on this machine, and print the name that
now addresses the store. The settings saved for the store stay with it.`,
		Example: `  kb store alias acme work
  kb store alias work --clear`,
		Args: func(cmd *cobra.Command, args []string) error {
			if clearAlias {
				return arguments([]string{"<store>"})(cmd, args)
			}
			return arguments([]string{"<store>", "<alias>"})(cmd, args)
		},
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.storeAlias(ctx, func(opened stores) (docstore.Store, error) {
				if clearAlias {
					return opened.ClearAlias(ctx, args[0])
				}
				return opened.SetAlias(ctx, args[0], args[1])
			})
		}),
	}
	cmd.Flags().BoolVar(&clearAlias, "clear", false, "Remove the alias")
	return cmd
}

func (a *app) newStoreForgetCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "forget <store>",
		Short: "Remove a store from this machine",
		Long: `Remove a store from this machine, with the settings saved for it here. Its
repository here goes only with the last registered store of that repository. A
store on GitHub is unchanged there, and kb store register adds it again. A local
store's repository is the only copy, so forgetting one deletes its documents and
needs --force.`,
		Example: `  kb store forget acme
  kb store forget scratch --force`,
		Args: arguments([]string{"<store>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.storeForget(ctx, args[0], force)
		}),
	}
	cmd.Flags().BoolVar(&force, "force", false, "Delete the only copy of a local store")
	return cmd
}

// resultOrNone is resultOf for an operation that changes something: its result
// is nil when it changed nothing.
func resultOrNone[T any](v T, err error) (*T, error) {
	result, ok := resultOf(v, err)
	if !ok {
		return nil, err
	}
	return &result, err
}

// starterSchema is the row schema of a new store.
func starterSchema() docformat.Schema {
	return docformat.Schema{
		{Name: "status", Type: docformat.FieldEnum, Values: []string{"draft", "accepted", "superseded"}},
		{Name: "summary", Type: docformat.FieldText},
		{Name: "tags", Type: docformat.FieldList},
		{Name: "related", Type: docformat.FieldRelation},
	}
}

func (a *app) storeInitLocal(ctx context.Context, name string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	created, err := resultOrNone(opened.InitLocal(ctx, docstore.NewLocalStore{Name: name, Schema: starterSchema()}))
	if created == nil {
		return reply{}, err
	}
	return reply{
		out:     render.Value(created.Store.AddressName),
		notices: []render.Notice{render.Noticef(render.TokenCreated, "store %s at %s", created.Store.Name, created.Path)},
		hints:   detailsHint(created.Store, err),
	}, err
}

// detailsHint names the command that shows a new store. After an error the only
// next action is the error's fix, so there is none.
func detailsHint(st docstore.Store, err error) []string {
	if err != nil {
		return nil
	}
	return []string{"For its details, run " + command("store", "get").Expand(gitlock.Literal(st.AddressName))}
}

func (a *app) storeInitHosted(ctx context.Context, n docstore.NewHostedStore) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	n.Schema = starterSchema()
	created, err := resultOrNone(opened.InitHosted(ctx, n))
	if created == nil {
		return reply{}, err
	}
	st := created.Store
	notices := []render.Notice{render.Noticef(render.TokenCreated, "store %s in the directory %q of %s, commit %s", st.Name, st.Directory, st.Repo, created.Commit)}
	var hints []string
	if created.Visibility == githost.VisibilityPublic {
		notices = append(notices, render.Noticef(render.TokenPublic,
			"anyone can see the author name and email on saves and locks, and the host and document on locks"))
		hints = append(hints, "To take no locks, see kb store init --help")
	}
	return reply{out: render.Value(st.AddressName), notices: append(notices, render.Aliased(st)...), hints: append(hints, detailsHint(st, err)...)}, err
}

func (a *app) storeRegister(ctx context.Context, repo string, aliases map[string]string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	done, err := resultOrNone(opened.Register(ctx, repo, aliases))
	if done == nil {
		return reply{}, err
	}
	var tried, held []attempt
	var notices []render.Notice
	var hints []string
	for _, o := range done.Stores {
		t := attempt{store: o.Store, label: fmt.Sprintf("directory %q", o.Directory), err: o.Err}
		if o.Name != "" {
			t.label += " (store " + o.Name + ")"
		}
		tried = append(tried, t)
		if o.Store == (docstore.Store{}) {
			continue
		}
		held = append(held, t)
		if known := o.Existing || o.Err != nil; known && done.MovedFrom != (docstore.Repo{}) {
			notices = append(notices, render.Moved(o.Store, done.MovedFrom))
		}
		// Existing is false for a registered store with an error, as for one just added.
		if o.Err != nil {
			continue
		}
		notices = append(notices, registeredStore(o))
		if alias := aliases[o.Name]; o.Existing && alias != "" && alias != o.Store.Alias {
			hints = append(hints, "To give store "+o.Store.AddressName+" that alias, run "+
				vocabulary().StoreAlias.Expand(gitlock.Literal(o.Store.AddressName), gitlock.Literal(alias)))
		}
	}
	out, fieldsErr := attemptTable(held, "name")
	if fieldsErr != nil {
		return reply{}, fieldsErr
	}
	failures, rolledUp := rollUp(len(tried), tried, render.TokenRegisterFailed, fault.Rollup{Summary: "store registrations failed"})
	if err == nil {
		err = rolledUp
	}
	if err != nil {
		hints = nil
	}
	return reply{out: out, notices: slices.Concat(notices, failures, aliasedAttempts(held)), hints: hints}, err
}

// registeredStore says what a registration did with a store that it left
// registered.
func registeredStore(o docstore.RegisterOutcome) render.Notice {
	text := "store " + o.Store.Name
	if o.Store.Alias != "" {
		text += ", alias " + o.Store.Alias
	}
	switch {
	case o.FormerDirectory != "":
		return render.Noticef(render.TokenRelocated, "%s, whose directory is now %q and was %q", text, o.Directory, o.FormerDirectory)
	case o.Existing:
		return render.Noticef(render.TokenExisting, "%s", text)
	}
	return render.Noticef(render.TokenAdded, "%s, of kind %s, in the directory %q", text, o.Kind.Name, o.Directory)
}

func (a *app) storeReclone(ctx context.Context, args []string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	done, err := resultOrNone(opened.ReplaceClone(ctx, args[0]))
	if done == nil {
		return reply{}, err
	}
	notices := render.StoreNotices([]docstore.Notice{{Store: done.Store, MovedFrom: done.MovedFrom}})
	return reply{out: render.Value(done.Store.AddressName), notices: append(notices, render.Aliased(done.Store)...)}, err
}

var storeColumns = []string{"name", "backend", "repo", "alias", "last_sync", "kind", "directory"}

func (a *app) storeList(ctx context.Context, fields []string) (reply, error) {
	selected, err := render.Fields(fields, storeColumns, storeColumns)
	if err != nil {
		return reply{}, err
	}
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	listed, err := opened.ListStores(ctx)
	if err != nil {
		return reply{}, err
	}
	var notices []render.Notice
	if slices.Contains(selected.Names(), "kind") {
		for _, st := range listed {
			if st.KindErr != nil {
				notices = append(notices, render.Noticef(render.TokenIncomplete, "the kind of store %s is not known: %s",
					st.Store.AddressName, render.Reason(withCode(st.KindErr))))
			}
		}
	}
	return reply{notices: notices, out: output.NewTable(selected, listed, func(st docstore.StoreStatus) map[string]any {
		return map[string]any{
			"name":      st.Store.Name,
			"backend":   string(st.Store.Backend),
			"repo":      st.Store.Repo.String(),
			"alias":     st.Store.Alias,
			"last_sync": render.Time(st.LastSync),
			"kind":      st.Kind.Name,
			"directory": st.Store.Directory,
		}
	})}, nil
}

func (a *app) storeGet(ctx context.Context, args []string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	details, err := opened.Details(ctx, args[0])
	if err != nil {
		found, _ := resultOf(details, err)
		return reply{notices: render.StoreNotices(found.Notices)}, err
	}
	notices := render.StoreNotices(details.Notices)
	var policy string
	var overrides []string
	if cfg := details.Config; cfg != nil {
		policy = string(cfg.DefaultPolicy)
		for _, dir := range slices.Sorted(maps.Keys(cfg.PolicyOverrides)) {
			overrides = append(overrides, dir+"="+string(cfg.PolicyOverrides[dir]))
		}
	} else {
		unknown := "policies"
		if details.KindErr != nil {
			unknown = "kind and policies"
		}
		notices = append(notices, render.Noticef(render.TokenIncomplete, "the %s of store %s are not known: %s",
			unknown, details.Store.AddressName, render.Reason(details.ConfigErr)))
	}
	st := details.Store
	return reply{out: render.Pairs{
		{"name", st.Name},
		{"alias", st.Alias},
		{"backend", string(st.Backend)},
		{"repo", st.Repo.String()},
		{"driver", string(details.Driver)},
		{"default policy", policy},
		{"overrides", strings.Join(overrides, ",")},
		{"read-only on this machine", strconv.FormatBool(details.ReadOnly)},
		{"sync TTL", duration.Format(details.SyncTTL)},
		{"last sync", render.Time(details.LastSync)},
		{"kind", details.Kind.Name},
		{"directory", st.Directory},
	}, notices: notices}, nil
}

func (a *app) storeConfigGet(ctx context.Context, args []string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	file, err := opened.ReadConfig(ctx, args[0])
	if err != nil {
		found, _ := resultOf(file, err)
		return reply{notices: render.StoreNotices(found.Notices)}, err
	}
	return reply{out: render.Raw(file.Source), notices: render.StoreNotices(file.Notices)}, nil
}

func (a *app) storeAlias(ctx context.Context, change func(stores) (docstore.Store, error)) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	before, err := registered(ctx, opened)
	if err != nil {
		return reply{}, err
	}
	st, err := resultOrNone(change(opened))
	if st == nil {
		return reply{}, err
	}
	r := reply{out: render.Value(st.AddressName)}
	i := slices.IndexFunc(before, func(b docstore.Store) bool { return b.Key == st.Key })
	if i >= 0 && before[i].Alias != "" && before[i].Alias != st.Alias {
		done := "was cleared"
		if st.Alias != "" {
			done = "was replaced by " + st.Alias
		}
		r.notices = append(r.notices, render.Noticef(render.TokenAlias, "%s %s", before[i].Alias, done))
	}
	r.notices = append(r.notices, render.Aliased(*st)...)
	return r, err
}

func (a *app) storeForget(ctx context.Context, name string, force bool) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	all, err := registered(ctx, opened)
	if err != nil {
		return reply{}, err
	}
	// Forget reports a name that addresses no store.
	if st, ok := addressed(name, all); ok && st.Backend == docstore.BackendLocal && !force {
		forget := vocabulary().StoreForget
		forget.Flags = []string{"--force"}
		return reply{}, fault.CodeInputRequired.New(
			fmt.Sprintf("store %s is on this machine only: its repository is the only copy, and forgetting the store deletes it", st.AddressName),
			"ask the user whether to delete the store's documents; only then run "+forget.Expand(gitlock.Literal(st.AddressName)))
	}
	forgotten, err := resultOrNone(opened.Forget(ctx, name))
	if forgotten == nil {
		return reply{}, err
	}
	notices, hints := removed(*forgotten, err)
	return reply{out: render.Value(forgotten.Store.AddressName), notices: notices, hints: hints}, err
}

// removed says what a forget that ended with err removed. The files are certainly
// gone only when it did not fail.
func removed(f docstore.ForgottenStore, err error) ([]render.Notice, []string) {
	name := f.Store.AddressName
	if f.Store.NonPortable() {
		name += " (named " + f.Store.Name + ")"
	}
	notices := []render.Notice{render.Noticef(render.TokenRemoved, "store %s from this machine", name)}
	switch {
	case err != nil && f.OnlyCopy:
		return notices, []string{"Files may remain at " + f.Path + ", and may be the only copy"}
	case err != nil && f.Path == "":
		return notices, []string{"Some of its files may remain; the repository stays, since another store here uses it"}
	case err != nil:
		return notices, []string{"Files may remain at " + f.Path}
	case f.OnlyCopy:
		return append(notices, render.Noticef(render.TokenRemoved, "the only copy of its documents, at %s", f.Path)), nil
	}
	args := []gitlock.Arg{gitlock.Literal(f.Store.Repo.String())}
	if f.Store.Alias != "" {
		args = append(args, gitlock.Literal("--alias"), gitlock.Pair(gitlock.Literal(f.Store.Name), gitlock.Literal(f.Store.Alias)))
	}
	return notices, []string{"To add it again, run " + vocabulary().StoreRegister.Expand(args...) +
		", which also adds every other store of the repository that is not registered here"}
}
