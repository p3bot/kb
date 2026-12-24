package cli

import (
	"context"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docstore"

	"github.com/p3bot/kb/internal/render"
)

func (a *app) newSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync [<store>...]",
		Short: "Bring stores up to date with their hosts",
		Long: `Sync the stores named, or every store, whatever their sync-ttl. Each is listed as
tab-separated values with no header: its name, ok or failed, and when it last
synced. A store on this machine only has nothing to sync.`,
		Args: cobra.ArbitraryArgs,
		RunE: a.run(a.sync),
	}
}

func (a *app) newReindexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the search index of every store",
		Long:  `Rebuild the search index of every store, and print the name of each one rebuilt.`,
		Args:  arguments(nil),
		RunE:  a.run(a.reindex),
	}
}

func (a *app) sync(ctx context.Context, args []string) (reply, error) {
	_, opened, err := a.openStores()
	if err != nil {
		return reply{}, err
	}
	outcomes, err := opened.Sync(ctx, args...)
	outcomes, ok := resultOf(outcomes, err)
	if !ok {
		return reply{}, err
	}
	tried := make([]attempt, len(outcomes))
	var found []docstore.Notice
	for i, o := range outcomes {
		tried[i] = attempt{store: o.Store, synced: o.LastSync, err: o.Err}
		n := docstore.Notice{Store: o.Store, MovedFrom: o.MovedFrom, LastSync: o.LastSync}
		// Any other cause is only the failure, and no read was served stale.
		if o.Err != nil && fault.Payload(o.Err).Code == docstore.CodeRepoReplaced.String() {
			n.Cause = o.Err
		}
		found = append(found, n)
	}
	out, fieldsErr := attemptTable(tried, "name", "result", "synced")
	if fieldsErr != nil {
		return reply{}, fieldsErr
	}
	failures, rolledUp := rollUp(tried, render.TokenSyncFailed, fault.Rollup{
		Summary: "stores not synced",
		Retry: func(names []string) string {
			return "run " + vocabulary().Sync.Expand(strings.Join(names, " "))
		},
	})
	if err == nil {
		err = rolledUp
	}
	return reply{out: out, notices: append(append(render.StoreNotices(found), failures...), aliasedAttempts(tried)...)}, err
}

func (a *app) reindex(ctx context.Context, _ []string) (reply, error) {
	_, opened, err := a.openStores()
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
	failures, rolledUp := rollUp(tried, render.TokenReindexFailed, fault.Rollup{Summary: "stores not reindexed"})
	if err == nil {
		err = rolledUp
	}
	return reply{out: out, notices: append(failures, aliasedAttempts(tried)...)}, err
}

// attempt is how a command that tries every store ended for one of them.
type attempt struct {
	store  docstore.Store
	synced time.Time
	err    error
}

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
		return map[string]any{"name": t.store.AddressName, "result": result, "synced": render.Time(t.synced)}
	}), nil
}

// rollUp returns one notice of token for each store that failed, and the
// command's error.
func rollUp(tried []attempt, token render.Token, r fault.Rollup) ([]render.Notice, error) {
	var notices []render.Notice
	var failures []fault.ItemFailure
	for _, t := range tried {
		if t.err == nil {
			continue
		}
		err := withCode(t.err)
		p := fault.Payload(err)
		notices = append(notices, render.Noticef(token, "%s: %s: %s; fix: %s", t.store.AddressName, p.Code, p.Message, p.Fix))
		failures = append(failures, fault.ItemFailure{Item: t.store.AddressName, Err: err})
	}
	return notices, r.Err(len(tried), failures)
}

func aliasedAttempts(tried []attempt) []render.Notice {
	stores := make([]docstore.Store, len(tried))
	for i, t := range tried {
		stores[i] = t.store
	}
	return render.Aliased(stores...)
}
