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
	var name, alias string
	cmd := &cobra.Command{
		Use:   "init (<repo> | --local <name>)",
		Short: "Create a store",
		Long: `Create a store and print its name. The name never changes.

With <repo>, the store is created in that GitHub repository, which must exist
and may be empty, by pushing one commit to its default branch. With --local, it
is created in a new repository that is on this machine only.

The store starts with the fields status, summary, tags, and related.`,
		Example: `  kb store init --local scratch
  kb store init github.com/acme/kb
  kb store init github.com/acme/kb --name docs`,
		Args: func(cmd *cobra.Command, args []string) error {
			if local {
				return arguments([]string{"--local <name>"})(cmd, args)
			}
			return arguments([]string{"<repo>"})(cmd, args)
		},
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if !local {
				return a.storeInitHosted(ctx, docstore.NewHostedStore{Repo: args[0], Name: name, Alias: alias})
			}
			if name != "" || alias != "" {
				return reply{}, fault.CodeInvalidArgument.New("kb store init --local takes no --name or --alias",
					"run kb store init --local <name>, with a name that no registered store has")
			}
			return a.storeInitLocal(ctx, args[0])
		}),
	}
	cmd.Flags().BoolVar(&local, "local", false, "Create the store on this machine only")
	cmd.Flags().StringVar(&name, "name", "", "Name of a store on GitHub (default the repository's owner)")
	cmd.Flags().StringVar(&alias, "alias", "", "Name for the store on this machine, needed when a registered store has its name")
	return cmd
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
now addresses the store. Settings saved for the store are not changed; a
settings: notice lists those that the change affects.`,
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
		notices: []render.Notice{render.Noticef(render.TokenCreated, "%s", created.Path)},
	}, err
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
	notices := []render.Notice{render.Noticef(render.TokenCreated, "%s is the clone of %s, where commit %s added config.cue",
		created.Path, st.Repo, created.Commit)}
	if created.Visibility == githost.VisibilityPublic {
		notices = append(notices, render.Noticef(render.TokenPublic,
			"anyone who can read %s can read its lock refs, which hold the holder's host and the document being edited; "+
				"to take no locks, run %s, set policy: default: \"optimistic\" in the copy, and check it in", st.Repo, vocabulary().ConfigCheckout.Expand(gitlock.Literal(st.AddressName))))
	}
	return reply{out: render.Value(st.AddressName), notices: append(notices, render.Aliased(st)...)}, err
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
	if added.Existing {
		has := "it still has no alias"
		if st.Alias != "" {
			has = "its alias is still " + st.Alias
		}
		notices = append(notices, render.Noticef(render.TokenExisting,
			"%s was already registered as store %s; %s, which %s changes", st.Repo, st.AddressName, has,
			vocabulary().StoreAlias.Expand(gitlock.Literal(st.AddressName), gitlock.Placeholder("<alias>"))))
	}
	notices = append(notices, render.StoreNotices(added.Notices)...)
	return reply{out: render.Value(st.AddressName), notices: append(notices, render.Aliased(st)...)}, err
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
	notices := append([]render.Notice{removed(*forgotten, err == nil)}, settings...)
	return reply{
		out:     render.Value(forgotten.Store.AddressName),
		notices: notices,
	}, errors.Join(err, listErr)
}

// removed says what a forget did with the store's repository, which is certain
// only when it was clean.
func removed(f docstore.ForgottenStore, clean bool) render.Notice {
	name := f.Store.AddressName
	if f.Store.NonPortable() {
		name += " (named " + f.Store.Name + ")"
	}
	text := fmt.Sprintf("store %s is no longer registered on this machine; ", name)
	if clean {
		text += "its repository here, " + f.Path + ", was deleted"
		if f.OnlyCopy {
			text += ", and was the only copy"
		}
	} else {
		text += "files may remain at " + f.Path
		if f.OnlyCopy {
			text += ", and may be the only copy"
		}
	}
	if f.Store.Repo != (docstore.Repo{}) {
		text += "; " + f.Store.Repo.String() + " on the host is unchanged"
	}
	return render.Noticef(render.TokenRemoved, "%s", text)
}

// affected returns the settings notice of a command that has changed which
// stores are registered, or their aliases, or none when no saved key is found.
func affected(ctx context.Context, opened stores, find func(after []docstore.Store) []config.InForce) ([]render.Notice, error) {
	after, err := registered(ctx, opened)
	if err != nil {
		return nil, fmt.Errorf("the change is made, but the saved settings it affects are not known: %w", err)
	}
	found := find(after)
	if len(found) == 0 {
		return nil, nil
	}
	parts := make([]string, len(found))
	for i, s := range found {
		if len(s.Stores) == 0 {
			parts[i] = fmt.Sprintf("%s is in force for no store, and is kept for a later store with the name or alias %s", s.Key, s.Key.Store)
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
		parts[i] = fmt.Sprintf("%s is now in force for %s %s", s.Key, noun, strings.Join(names, ", "))
	}
	return []render.Notice{render.Noticef(render.TokenSettings, "no saved setting was changed; %s", strings.Join(parts, "; "))}, nil
}
