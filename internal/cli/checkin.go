package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/render"
)

func (a *app) newCheckinCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "checkin <path>",
		Short: "Save a checkout and end it",
		Long: `Commit a checkout's files and staged metadata together, end the checkout, and
print the document's address. A checkout with no change ends without a commit.

A checkin that is refused keeps the checkout and prints the path of its file. When
another writer changed the same document, the checkout first takes in their
change: review it with kb diff <path>, then check in again.

A document that the checkout emptied is refused. To delete a document instead,
discard the checkout and run kb delete.

A new document takes its name from its file, <id>-<name>.md.

` + checkoutHelp,
		Example: `  kb checkin ~/.agents/p3bot/kb/checkouts/acme-x4p2k9m7qa/k7m2p9x4qa/b3d5/k7m2p9x4qa-login.md
  kb checkin .`,
		Args: arguments([]string{"<path>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			path, err := a.checkoutPath(args[0])
			if err != nil {
				return reply{}, err
			}
			r, err := a.openReading(false)
			if err != nil {
				return reply{}, err
			}
			done, err := r.opened.Checkin(ctx, path)
			return r.checkedIn(ctx, done, err)
		}),
	}
}

// checkedIn is the reply of a checkin that returned done and err.
func (r *reading) checkedIn(ctx context.Context, done docstore.CheckedIn, err error) (reply, error) {
	done, ok := resultOf(done, err)
	if !ok {
		return r.finish(ctx, reply{}, err, nil)
	}
	r.add(done.Notices)
	var rep reply
	if done.Rebase != nil {
		// The error block has the row conflicts.
		files := *done.Rebase
		files.RowConflicts = nil
		rep.notices = append(rep.notices, r.rebased(done.CheckoutInfo, files, true))
	}
	if done.Commit != "" {
		rep.notices = append(rep.notices, committed(done))
	}
	v := vocabulary()
	switch {
	case checkoutKept(done, err):
		rep.out = render.Value(done.Path)
		rep.interrupted = "run " + v.Checkin.Expand(gitlock.Literal(done.Path)) + " to finish"
		if done.Rebase != nil {
			rep.interrupted = "run " + v.Diff.Expand(gitlock.Literal(done.Path)) + " to review the rebase and settle any conflict, then run " +
				v.Checkin.Expand(gitlock.Literal(done.Path))
		}
	case done.Commit != "":
		rep.out = render.Value(r.checkoutName(done.CheckoutInfo))
		rep.interrupted = "the edit is committed and the checkout has ended, so do not run the command again"
	case done.Lock != "":
		rep.interrupted = "the store already holds the edit and the checkout has ended, so do not run the command again"
		rep.out = render.Value(r.checkoutName(done.CheckoutInfo))
		rep.notices = append(rep.notices, render.Noticef(render.TokenUnchanged,
			"the store already holds all that is in the checkout, so nothing was committed and the checkout has ended; %s", lockEnd(done.Lock)))
	default:
		// There is no result to show: another command ended the checkout, or the
		// checkin of a create stopped before it opened the checkout, which is then
		// still there.
		rep.interrupted = "run " + v.Checkouts.Expand() + "; if " + done.Path + " is listed, run " +
			v.Checkin.Expand(gitlock.Literal(done.Path)) + " or " + v.Discard.Expand(gitlock.Literal(done.Path)) + "; if it is not, run the command again"
		err = fault.WithResult(err, nil)
	}
	return r.finish(ctx, rep, err, nil)
}

// checkoutKept reports whether a checkin that returned done and err left its
// checkout in place. docstore says so with a detail, except on a usage error,
// which it raises only before a commit and always keeps the checkout for.
func checkoutKept(done docstore.CheckedIn, err error) bool {
	if err == nil {
		return false
	}
	p := fault.Payload(err)
	return (done.Commit == "" && p.Exit() == fault.ExitUsage) ||
		slices.ContainsFunc(p.Details, func(d [2]string) bool { return d[0] == "kept" })
}

func committed(done docstore.CheckedIn) render.Notice {
	text := render.Commit(done.Commit)
	if len(done.StagedFields) > 0 {
		text += ", with the " + stagedMetadata(done.StagedFields)
	}
	for _, change := range []struct {
		what  string
		files []string
	}{{"added", done.Added}, {"replaced", done.Replaced}, {"removed", done.Removed}} {
		if len(change.files) > 0 {
			text += "; attachments " + change.what + ": " + strings.Join(change.files, ", ")
		}
	}
	return render.Noticef(render.TokenCommitted, "%s", text)
}

// rebased says how the checkout was brought up to the head. docstore reports a
// rebase only once, so the command that gets one must print this. review points
// at the diff, for a command that has not printed it.
func (r *reading) rebased(c docstore.CheckoutInfo, b docstore.Rebase, review bool) render.Notice {
	text := "clean"
	if len(b.Conflicts) > 0 {
		text = "conflicted in " + strings.Join(b.Conflicts, ", ")
	}
	if len(b.HeadCopies) > 0 {
		text += "; the other version of each file kb did not overwrite is at " + strings.Join(b.HeadCopies, ", ")
	}
	if b.Renamed {
		text += "; the document was renamed at the head, and its file is now " + c.Path
	}
	text += "; the checkout now holds the head's changes too"
	if review {
		text += ": run " + vocabulary().Diff.Expand(gitlock.Literal(c.Path)) + " to review it"
	}
	if len(b.RowConflicts) > 0 {
		fields := make([]string, len(b.RowConflicts))
		for i, f := range b.RowConflicts {
			fields[i] = fmt.Sprintf("%s (head %s, staged %s)", f.Field, orNone(f.Head), orNone(f.Staged))
		}
		text += "; the head also changed staged metadata, and the next checkin commits the staged values: " +
			strings.Join(fields, ", ") + "; run " + vocabulary().MetaGet.Expand(gitlock.Literal(r.checkoutName(c))) + " to review them"
	}
	return render.Noticef(render.TokenRebased, "%s", text)
}

// orNone is a value as an error block writes it.
func orNone(v docformat.Value) string {
	if v.Kind() == 0 {
		return "none"
	}
	return v.String()
}

func lockEnd(end docstore.LockEnd) string {
	switch end {
	case docstore.LockReleased:
		return "its lock was released"
	case docstore.LockSkipped:
		return "its lock was no longer its own, so the release was skipped"
	case docstore.LockNone:
	}
	return "it held no lock"
}

func (a *app) newDiscardCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "discard <path>",
		Short: "Drop a checkout without saving it",
		Long: `End a checkout and delete its files and staged metadata, committing nothing. Its
document stays as committed; a new one is never saved. Discard only a checkout
that this session made, or that the user says to discard.

` + checkoutHelp,
		Example: `  kb discard ~/.agents/p3bot/kb/checkouts/acme-x4p2k9m7qa/k7m2p9x4qa/b3d5/k7m2p9x4qa-login.md
  kb discard .`,
		Args: arguments([]string{"<path>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.discard(ctx, args[0])
		}),
	}
}

func (a *app) discard(ctx context.Context, path string) (reply, error) {
	path, err := a.checkoutPath(path)
	if err != nil {
		return reply{}, err
	}
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	gone, err := r.opened.Discard(ctx, path)
	if err != nil {
		return reply{}, err
	}
	staged := "it had no staged metadata"
	if gone.DroppedStaged {
		staged = "its " + stagedMetadata(gone.StagedFields) + " went with it"
	}
	notices := []render.Notice{render.Noticef(render.TokenRemoved, "the checkout and its files are gone; %s; %s", staged, lockEnd(gone.Lock))}
	if gone.New {
		notices = append(notices, render.Noticef(render.TokenNew, "document %s was never checked in, so it had no address and nothing of it is saved", gone.ID))
	}
	return r.finish(ctx, reply{out: render.Value(r.checkoutName(gone.CheckoutInfo)), notices: notices}, nil, nil)
}
