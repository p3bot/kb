package cli

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/render"
)

func (a *app) newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync [<store>...]",
		Short: "Bring stores up to date with their hosts",
		Long: `Sync the stores named, or every store, whatever their sync-ttl. Each is listed as
tab-separated values with no header: its name, ok or failed, and when it last
synced. A store on this machine only has nothing to sync.

An unregistered: notice names a directory of a synced repository that holds a store
which this machine has not registered from there. The store may have been left out on
purpose, or be a copy of a registered one, so only the user decides what to do.`,
		Example: `  kb sync
  kb sync acme docs`,
		Args: cobra.ArbitraryArgs,
		RunE: a.run(a.sync),
	}
}

func (a *app) newReindexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the search index of every store",
		Long:  `Rebuild the search index of every store, and print the name of each one rebuilt.`,
		Example: `  kb reindex
  kb reindex --debug`,
		Args: arguments(nil),
		RunE: a.run(a.reindex),
	}
}

func (a *app) sync(ctx context.Context, args []string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	all, err := opened.Sync(ctx, args...)
	all, ok := resultOf(all, err)
	if !ok {
		return reply{}, err
	}
	tried := make([]attempt, len(all.Stores))
	var found []docstore.Notice
	for i, o := range all.Stores {
		tried[i] = attempt{store: o.Store, synced: o.LastSync, err: o.Err}
		found = append(found, withoutStale(docstore.Notice{Store: o.Store, MovedFrom: o.MovedFrom, LastSync: o.LastSync, Cause: o.Err}))
	}
	out, fieldsErr := attemptTable(tried, "name", "result", "synced")
	if fieldsErr != nil {
		return reply{}, fieldsErr
	}
	failures, rolledUp := rollUpSync(len(tried), tried)
	if err == nil {
		err = rolledUp
	}
	return reply{out: out, notices: slices.Concat(render.StoreNotices(found), failures, unregistered(all), aliasedAttempts(tried))}, err
}

// unregistered names the directories that a sync found to hold a store and that no
// store is registered from. A copy has the name of a registered store, so the
// notice is of the directory and never says that the store is missing.
func unregistered(all docstore.Synced) []render.Notice {
	var out []render.Notice
	for _, u := range all.Unregistered {
		out = append(out, render.Noticef(render.TokenUnregistered, "directory %q of %s holds a store named %s, of kind %s, and this machine has no store registered from that directory; what to do about it is the user's decision: %s",
			u.Directory, u.Repo, u.Name, u.Kind.Name, u.Fix))
	}
	if all.UnregisteredErr != nil {
		out = append(out, render.Noticef(render.TokenIncomplete, "directories that hold an unregistered store may be missing from what this names: %v", all.UnregisteredErr))
	}
	return out
}

func (a *app) reindex(ctx context.Context, _ []string) (reply, error) {
	opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	outcomes, err := opened.Reindex(ctx)
	outcomes, ok := resultOf(outcomes, err)
	if !ok {
		return reply{}, err
	}
	tried := make([]attempt, len(outcomes))
	var rebuilt []attempt
	for i, o := range outcomes {
		tried[i] = attempt{store: o.Store, err: o.Err}
		if o.Err == nil {
			rebuilt = append(rebuilt, tried[i])
		}
	}
	out, fieldsErr := attemptTable(rebuilt, "name")
	if fieldsErr != nil {
		return reply{}, fieldsErr
	}
	failures, rolledUp := rollUp(len(tried), tried, render.TokenReindexFailed, fault.Rollup{Summary: "stores not reindexed"})
	if err == nil {
		err = rolledUp
	}
	return reply{out: out, notices: append(failures, aliasedAttempts(tried)...)}, err
}

// attempt is how a command that tries every store ended for one of them.
type attempt struct {
	store docstore.Store
	// label names what was tried where there is no registered store.
	label  string
	synced time.Time
	err    error
}

func (t attempt) name() string { return cmp.Or(t.store.AddressName, t.label) }

func attemptTable(tried []attempt, columns ...string) (output.Table, error) {
	selected, err := render.Fields(nil, columns, columns)
	if err != nil {
		return output.Table{}, err
	}
	return output.NewTable(selected, tried, func(t attempt) map[string]any {
		result := "ok"
		if t.err != nil {
			result = "failed"
		}
		return map[string]any{"name": t.name(), "result": result, "synced": render.Time(t.synced)}
	}), nil
}

// withoutStale drops from n a cause that is told as a failure to sync, and so is
// not a read served stale. A replaced repository keeps its own notice.
func withoutStale(n docstore.Notice) docstore.Notice {
	if n.Cause != nil && fault.Payload(n.Cause).Code != docstore.CodeRepoReplaced.String() {
		n.Cause = nil
	}
	return n
}

// rollUpSync is rollUp for stores that were to be synced.
func rollUpSync(requested int, tried []attempt) ([]render.Notice, error) {
	return rollUp(requested, tried, render.TokenSyncFailed, fault.Rollup{
		Summary: "stores not synced",
		Retry: func(names []string) string {
			stores := make([]gitlock.Arg, len(names))
			for i, name := range names {
				stores[i] = gitlock.Literal(name)
			}
			return "run " + vocabulary().Sync.Expand(stores...)
		},
	})
}

// rollUp returns one notice of token for each of tried that failed, and
// the command's error over the number of stores requested.
func rollUp(requested int, tried []attempt, token render.Token, r fault.Rollup) ([]render.Notice, error) {
	var notices []render.Notice
	var failures []fault.ItemFailure
	for _, t := range tried {
		if t.err == nil {
			continue
		}
		err := withCode(t.err)
		notices = append(notices, render.Noticef(token, "%s: %s", t.name(), render.Reason(err)))
		failures = append(failures, fault.ItemFailure{Item: t.name(), Err: err})
	}
	return notices, r.Err(requested, failures)
}

func aliasedAttempts(tried []attempt) []render.Notice {
	stores := make([]docstore.Store, len(tried))
	for i, t := range tried {
		stores[i] = t.store
	}
	return render.Aliased(stores...)
}
