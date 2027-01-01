package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/render"
)

var lockFields = []string{"store", "address", "id", "kind", "holder", "host", "started", "age", "problem"}

func (a *app) newLockCmd() *cobra.Command {
	return group("lock", "Show who is editing documents", `  kb lock list
  kb lock get acme:designs/login`, a.newLockListCmd(), a.newLockGetCmd(), a.newLockReleaseCmd())
}

func (a *app) newLockListCmd() *cobra.Command {
	var fields []string
	cmd := &cobra.Command{
		Use:   "list [<store>]",
		Short: "List the locks of documents",
		Long: `List the locks of a store, or of every store of documents, oldest first, as
tab-separated values with no header: ` + strings.Join(lockFields, ", ") + `.

The kind is checkout for a document being edited, or command for one that a
command is changing. The address is empty when no document has the id. A problem
says why kb cannot read a lock, which is held all the same.

Locks are read from each store's host, never from this machine's copy.`,
		Example: `  kb lock list
  kb lock list acme --fields address,holder,host,age`,
		Args: arguments(nil, "<store>"),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if len(args) > 0 && args[0] == "" {
				return reply{}, fault.CodeInvalidArgument.New("the store is empty", "name a store, or leave the argument out to list the locks of every store of documents")
			}
			return a.lockList(ctx, args, fields)
		}),
	}
	cmd.Flags().StringSliceVar(&fields, "fields", nil, "Fields to list, comma-separated")
	return cmd
}

func (a *app) lockList(ctx context.Context, args, fields []string) (reply, error) {
	selected, err := render.Fields(fields, lockFields, lockFields)
	if err != nil {
		return reply{}, err
	}
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	var locks []docstore.Lock
	list := func(store string) error {
		listed, err := r.opened.ListLocks(ctx, store)
		found, _ := resultOf(listed, err)
		r.add(found.Notices)
		if err == nil {
			locks = append(locks, found.Locks...)
		}
		return withoutResult(err)
	}
	var failures []render.Notice
	if len(args) > 0 {
		if err := list(args[0]); err != nil {
			return r.finish(ctx, reply{}, err, nil)
		}
	} else {
		all, listErr := ownStores(ctx, r.opened)
		if listErr != nil {
			return reply{}, listErr
		}
		var tried []attempt
		for _, st := range all {
			storeErr := list(st.AddressName)
			if ctx.Err() != nil {
				return r.finish(ctx, reply{}, cmp.Or(storeErr, ctx.Err()), nil)
			}
			if storeErr != nil {
				r.named = append(r.named, st)
			}
			tried = append(tried, attempt{store: st, err: storeErr})
		}
		failures, err = rollUp(len(tried), tried, render.TokenLockListFailed, fault.Rollup{
			Summary: "stores' locks not listed",
			Retry:   func([]string) string { return "run kb lock list again" },
		})
	}
	slices.SortStableFunc(locks, func(a, b docstore.Lock) int {
		return cmp.Or(a.Start.Compare(b.Start), strings.Compare(a.Store.AddressName, b.Store.AddressName), strings.Compare(a.ID, b.ID))
	})
	if names := selected.Names(); slices.Contains(names, "store") || slices.Contains(names, "address") {
		for _, l := range locks {
			r.named = append(r.named, l.Store)
		}
	}
	out := output.NewTable(selected, locks, func(l docstore.Lock) map[string]any {
		cells := map[string]any{}
		for _, pair := range lockPairs(l.Store, l.Address, l.ID, &l) {
			cells[pair[0]] = pair[1]
		}
		return cells
	})
	return r.finish(ctx, reply{out: out, notices: failures}, err, nil)
}

// lockPairs is the labels of a document's lock and their values. The values of
// the lock itself are empty when lock is nil.
func lockPairs(st docstore.Store, address docaddress.Address, id string, lock *docstore.Lock) render.Pairs {
	name := ""
	if address != (docaddress.Address{}) {
		name = address.String()
	}
	var info gitlock.Info
	var age, pid, limit string
	if lock != nil {
		info = lock.Info
		age = duration.Format(info.Age)
		if info.PID != 0 {
			pid = strconv.Itoa(info.PID)
		}
		if info.Limit != 0 {
			limit = duration.Format(info.Limit)
		}
	}
	return render.Pairs{
		{"store", st.AddressName},
		{"address", name},
		{"id", id},
		{"kind", string(info.Kind)},
		{"holder", info.Holder},
		{"host", info.Host},
		{"pid", pid},
		{"started", render.Time(info.Start)},
		{"age", age},
		{"limit", limit},
		{"token", info.Token},
		{"problem", info.Problem},
	}
}

func (a *app) newLockGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <document>",
		Short: "Show a document's lock",
		Long: `Print the lock of a document as label-value pairs, with empty values and an
unlocked: notice when it is not locked. The lock is read from the store's host,
never from this machine's copy.

` + documentHelp + ` The full id of a lock
whose document does not exist is accepted too.`,
		Example: `  kb lock get acme:designs/login
  kb lock get k7m2p9x4qa`,
		Args: arguments([]string{"<document>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			r, err := a.openReading(false)
			if err != nil {
				return reply{}, err
			}
			state, err := r.opened.GetLock(ctx, a.input(ctx, args[0]))
			found, _ := resultOf(state, err)
			r.add(found.Notices)
			if err != nil {
				return r.finish(ctx, reply{}, withoutResult(err), nil)
			}
			r.named = append(r.named, state.Store)
			name := documentName(state.Address, state.ID)
			var notices []render.Notice
			if state.ByFragment {
				notices = append(notices, render.Noticef(render.TokenResolved, "%s", name))
			}
			if state.Lock == nil {
				notices = append(notices, render.Noticef(render.TokenUnlocked, "%s is not locked", name))
			}
			return r.finish(ctx, reply{out: lockPairs(state.Store, state.Address, state.ID, state.Lock), notices: notices}, nil, nil)
		}),
	}
}

func (a *app) newLockReleaseCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "release <document> --force",
		Short: "End another checkout's lock, when the user says to",
		Long: `End the lock of a document, whoever holds it, and print the document's address.
The holder can then no longer check in, so only the user decides to do this.

` + exactHelp + ` The full id of
a lock whose document does not exist is accepted too.`,
		Example: `  kb lock release acme:designs/login --force
  kb lock release k7m2p9x4qa --force`,
		Args: arguments([]string{"<document>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if !force {
				return reply{}, fault.CodeInputRequired.New("kb lock release needs --force, since the holder of the lock can then no longer check in",
					"run "+command("lock", "get").Expand(gitlock.Literal(args[0]))+" and "+userDecides(args[0]))
			}
			return a.lockRelease(ctx, args[0])
		}),
	}
	cmd.Flags().BoolVar(&force, "force", false, "Confirm that the user decided to release the lock")
	return cmd
}

// userDecides leaves the release of a document's lock to the user.
func userDecides(document string) string {
	return "report the holder to the user; only the user decides whether to run " + vocabulary().LockRelease.Expand(gitlock.Literal(document))
}

func (a *app) lockRelease(ctx context.Context, document string) (reply, error) {
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	released, err := r.opened.ForceRelease(ctx, a.input(ctx, document))
	found, _ := resultOf(released, err)
	r.add(found.Notices)
	if err != nil {
		// The release may have landed, and another holder may have the lock since,
		// so running the command again could end a lock the user did not mean.
		check := "run " + command("lock", "get").Expand(gitlock.Literal(document)) + "; if it is still locked, " + userDecides(document)
		err = withoutResult(err)
		if fault.Payload(withCode(err)).Transient() {
			err = withFix(err, check)
		}
		return r.finish(ctx, reply{interrupted: check}, err, nil)
	}
	name := documentName(released.Address, released.ID)
	if released.Address != (docaddress.Address{}) {
		r.named = append(r.named, released.Store)
	}
	notice := render.Noticef(render.TokenUnlocked, "%s was not locked, so nothing was released", name)
	if released.Lock != nil {
		notice = releasedLock(*released.Lock)
	}
	return r.finish(ctx, reply{out: render.Value(name), notices: []render.Notice{notice}}, nil, nil)
}

// releasedLock says whose lock was released.
func releasedLock(l docstore.Lock) render.Notice {
	since := fmt.Sprintf("started %s, %s ago", render.Time(l.Start), duration.Format(l.Age))
	if l.Problem != "" {
		return render.Noticef(render.TokenReleased, "a lock whose holder is unknown, %s; kb could not read it: %s", since, l.Problem)
	}
	return render.Noticef(render.TokenReleased, "the %s lock of %s on host %s, pid %d, %s", l.Kind, l.Holder, l.Host, l.PID, since)
}
