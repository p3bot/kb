package cli

import (
	"context"
	"errors"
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

	"github.com/p3bot/kb/internal/config"
	"github.com/p3bot/kb/internal/render"
)

const storeLong = `Create, register, and inspect document stores. A store is the .docstore/
directory of one git repository, on GitHub or on this machine only.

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
			Long: `Print a store's names, repository, lock policies, and settings on this machine,
as label-value pairs. An incomplete: notice says that the store's config.cue
cannot be used, and that the policies are then empty because they are not known.`,
			Example: `  kb store get acme
  kb store get docs`,
			Args: arguments([]string{"<store>"}),
			RunE: a.run(a.storeGet),
		},
		a.newStoreAliasCmd(),
		a.newStoreForgetCmd(),
		storeConfig,
	)
	cmd.Long = storeLong
	return cmd
}

func (a *app) newStoreInitCmd() *cobra.Command {
	var local bool
	var alias string
	cmd := &cobra.Command{
		Use:   "init <name> (<repo> | --local)",
		Short: "Create a store",
		Long: `Create a store and print the name that addresses it. The name <name> is the
same on every machine, starts every document address, and never changes.

With <repo>, the store is created in that GitHub repository, which must exist
and may be empty, by pushing one commit to its default branch. With --local, it
is created in a new repository that is on this machine only.

The store starts with the fields status, summary, tags, and related.

A store locks a document while it is edited. In a public repository anyone can
read the locks. To take none, run kb store config checkout <store>, set
policy: default: "optimistic" in the file, and save it with kb checkin <path>.`,
		Example: `  kb store init acme github.com/acme/kb
  kb store init scratch --local`,
		Args: func(cmd *cobra.Command, args []string) error {
			return initArguments(cmd, args, local)
		},
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if !local {
				return a.storeInitHosted(ctx, docstore.NewHostedStore{Repo: args[1], Name: args[0], Alias: alias})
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
	const forms = "run kb store init <name> <repo> for a store on GitHub, or kb store init <name> --local for one on this machine only"
	switch {
	case len(args) > 0 && args[0] == "":
		return fault.CodeInvalidArgument.New("the store's name is empty", forms)
	case len(args) == 0:
		return fault.CodeInputRequired.New("kb store init needs <name>, and <repo> or --local", forms)
	case local && len(args) == 2:
		return fault.CodeInvalidArgument.New("kb store init takes <repo> or --local, not both", forms)
	case local:
		return arguments([]string{"<name>"})(cmd, args)
	case len(args) == 1:
		return fault.CodeInputRequired.New("kb store init needs <name>, and <repo> or --local; only one argument was given", forms)
	}
	return arguments([]string{"<name>", "<repo>"})(cmd, args)
}

func (a *app) newStoreRegisterCmd() *cobra.Command {
	var alias string
	cmd := &cobra.Command{
		Use:   "register <repo>",
		Short: "Add a store that exists on GitHub to this machine",
		Long: `Clone the repository of an existing store, add the store to this machine, and
print its name. Nothing is written to the repository.`,
		Example: `  kb store register github.com/acme/kb
  kb store register https://github.com/other/kb --alias other`,
		Args: arguments([]string{"<repo>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.storeRegister(ctx, args[0], alias)
		}),
	}
	cmd.Flags().StringVar(&alias, "alias", "", "Name for the store on this machine, needed when a registered store has its name")
	return cmd
}

func (a *app) newStoreListCmd() *cobra.Command {
	var fields []string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the registered stores",
		Long: `List the registered stores as tab-separated values with no header:
` + strings.Join(storeFields, ", ") + `.`,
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
now addresses the store. Settings saved for the store are not changed; each one
that the change affects is named in its own settings: notice.`,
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
		Long: `Remove a store, and its repository here, from this machine. A store on GitHub is
unchanged there, and kb store register adds it again. A local store's repository
is the only copy, so forgetting one deletes its documents and needs --force.

Settings saved for the store are kept.`,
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
	_, opened, err := a.openStores()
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
	_, opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	n.Schema = starterSchema()
	created, err := resultOrNone(opened.InitHosted(ctx, n))
	if created == nil {
		return reply{}, err
	}
	st := created.Store
	notices := []render.Notice{render.Noticef(render.TokenCreated, "store %s in %s commit %s", st.Name, st.Repo, created.Commit)}
	var hints []string
	if created.Visibility == githost.VisibilityPublic {
		notices = append(notices, render.Noticef(render.TokenPublic,
			"anyone can see the author name and email on saves and locks, and the host and document on locks"))
		hints = append(hints, "To take no locks, see kb store init --help")
	}
	return reply{out: render.Value(st.AddressName), notices: append(notices, render.Aliased(st)...), hints: append(hints, detailsHint(st, err)...)}, err
}

func (a *app) storeRegister(ctx context.Context, repo, alias string) (reply, error) {
	_, opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	added, err := resultOrNone(opened.Register(ctx, repo, alias))
	if added == nil {
		return reply{}, err
	}
	st := added.Store
	var notices []render.Notice
	var hints []string
	if added.Existing {
		text, change := "store "+st.Name, "To give it an alias, run "
		if st.Alias != "" {
			text, change = text+", alias "+st.Alias, "To change the alias, run "
		}
		notices = append(notices, render.Noticef(render.TokenExisting, "%s", text))
		if err == nil {
			hints = append(hints, change+vocabulary().StoreAlias.Expand(gitlock.Literal(st.AddressName), gitlock.Placeholder("<alias>")))
		}
	}
	notices = append(notices, render.StoreNotices(added.Notices)...)
	return reply{out: render.Value(st.AddressName), notices: append(notices, render.Aliased(st)...), hints: hints}, err
}

var storeFields = []string{"name", "backend", "repo", "alias", "last_sync"}

func (a *app) storeList(ctx context.Context, fields []string) (reply, error) {
	selected, err := render.Fields(fields, storeFields, storeFields)
	if err != nil {
		return reply{}, err
	}
	_, opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	listed, err := opened.ListStores(ctx)
	if err != nil {
		return reply{}, err
	}
	return reply{out: output.NewTable(selected, listed, func(st docstore.StoreStatus) map[string]any {
		return map[string]any{
			"name":      st.Store.Name,
			"backend":   string(st.Store.Backend),
			"repo":      st.Store.Repo.String(),
			"alias":     st.Store.Alias,
			"last_sync": render.Time(st.LastSync),
		}
	})}, nil
}

func (a *app) storeGet(ctx context.Context, args []string) (reply, error) {
	_, opened, err := a.openStores()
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
		p := fault.Payload(details.ConfigErr)
		notices = append(notices, render.Noticef(render.TokenIncomplete, "the policies of store %s are not known: %s: %s; fix: %s",
			details.Store.AddressName, p.Code, p.Message, p.Fix))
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
	}, notices: notices}, nil
}

func (a *app) storeConfigGet(ctx context.Context, args []string) (reply, error) {
	_, opened, err := a.openStores()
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
	cfg, opened, err := a.openStores()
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
	settings, listErr := affected(ctx, opened, func(after []docstore.Store) []config.InForce {
		return cfg.AfterAlias(st.Key, before, after)
	})
	r.notices = append(append(r.notices, settings...), render.Aliased(*st)...)
	return r, errors.Join(err, listErr)
}

func (a *app) storeForget(ctx context.Context, name string, force bool) (reply, error) {
	cfg, opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	before, err := registered(ctx, opened)
	if err != nil {
		return reply{}, err
	}
	// Forget reports a name that addresses no store.
	if st, ok := config.Addressed(name, before); ok && st.Backend == docstore.BackendLocal && !force {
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
	settings, listErr := affected(ctx, opened, func(after []docstore.Store) []config.InForce {
		return cfg.AfterForget(forgotten.Store.Key, before, after)
	})
	notices, hints := removed(*forgotten, err)
	return reply{
		out:     render.Value(forgotten.Store.AddressName),
		notices: append(notices, settings...),
		hints:   hints,
	}, errors.Join(err, listErr)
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
	case err != nil:
		return notices, []string{"Files may remain at " + f.Path}
	case f.OnlyCopy:
		return append(notices, render.Noticef(render.TokenRemoved, "the only copy of its documents, at %s", f.Path)), nil
	}
	args := []gitlock.Arg{gitlock.Literal(f.Store.Repo.String())}
	if f.Store.Alias != "" {
		args = append(args, gitlock.Literal("--alias"), gitlock.Literal(f.Store.Alias))
	}
	return notices, []string{"To add it again, run " + vocabulary().StoreRegister.Expand(args...)}
}

// affected returns the settings notices of a command that has changed which
// stores are registered, or their aliases, or none when no saved key is found.
func affected(ctx context.Context, opened stores, find func(after []docstore.Store) []config.InForce) ([]render.Notice, error) {
	after, err := registered(ctx, opened)
	if err != nil {
		return nil, fmt.Errorf("the change is made, but the saved settings it affects are not known: %w", err)
	}
	found := find(after)
	notices := make([]render.Notice, len(found))
	for i, s := range found {
		if len(s.Stores) == 0 {
			notices[i] = render.Noticef(render.TokenSettings, "%s is still saved", s.Key)
			continue
		}
		names := make([]string, len(s.Stores))
		for j, st := range s.Stores {
			names[j] = st.AddressName
			if st.Alias != "" && st.Alias != st.AddressName {
				names[j] += " (alias " + st.Alias + ")"
			}
		}
		noun := "store"
		if len(names) > 1 {
			noun = "stores"
		}
		notices[i] = render.Noticef(render.TokenSettings, "%s now applies to %s %s", s.Key, noun, strings.Join(names, ", "))
	}
	return notices, nil
}
