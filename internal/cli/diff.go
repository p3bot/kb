package cli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docstore"

	"github.com/p3bot/kb/internal/render"
)

func (a *app) newDiffCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diff <path>",
		Short: "Show what a checkin would change",
		Long: `Print a unified diff of a checkout's files against the commit they were copied
from, or last brought up to. Staged metadata is not in it: a staged: notice names
the fields.

` + checkoutHelp,
		Example: `  kb diff ~/.agents/p3bot/docstore/checkouts/acme-x4p2k9m7qa/k7m2p9x4qa/b3d5/k7m2p9x4qa-login.md
  kb diff .`,
		Args: arguments([]string{"<path>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.diff(ctx, args[0])
		}),
	}
}

func (a *app) diff(ctx context.Context, path string) (reply, error) {
	path, err := a.checkoutPath(path)
	if err != nil {
		return reply{}, err
	}
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	d, err := r.opened.Diff(ctx, path)
	found, _ := resultOf(d, err)
	notices, hints := r.finished(found.CheckoutInfo, found.Rebase, err != nil)
	if err != nil {
		return r.finish(ctx, reply{notices: notices, hints: hints}, err, nil)
	}
	if d.Staged {
		notices = append(notices, stagedFields(r.checkoutName(d.CheckoutInfo), d.StagedFields))
	}
	if d.Unchanged {
		notices = append(notices, render.Noticef(render.TokenUnchanged, "neither the files nor the metadata changed, so a checkin would commit nothing"))
	}
	return r.finish(ctx, reply{out: render.Raw(d.Text), notices: notices, hints: hints}, nil, nil)
}

// finished returns the notices and hints of the interrupted rebase that a command finished
// before its own work, or none when b is nil. review is as in rebased.
func (r *reading) finished(c docstore.CheckoutInfo, b *docstore.Rebase, review bool) ([]render.Notice, []string) {
	if b == nil {
		return nil, nil
	}
	return r.rebased(c, *b, review)
}

func (a *app) newAttachCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "attach <path> <file>",
		Short: "Add a file to a document's checkout",
		Long: `Copy a file into a document's checkout as an attachment, and print the markdown
that links to it, to put in the document. The next checkin saves both.

To replace or remove an attachment, overwrite or delete its file in the checkout.

` + checkoutHelp,
		Example: `  kb attach . ~/diagrams/sequence.svg
  kb attach . /tmp/shot-1.png --name login-form.png`,
		Args: arguments([]string{"<path>", "<file>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.attach(ctx, args[0], args[1], name)
		}),
	}
	cmd.Flags().StringVar(&name, "name", "", "Name for the attachment, with its extension (default the file's own)")
	return cmd
}

func (a *app) attach(ctx context.Context, path, file, name string) (reply, error) {
	path, err := a.checkoutPath(path)
	if err != nil {
		return reply{}, err
	}
	if file == "" {
		return reply{}, fault.CodeInvalidArgument.New("the file to attach is empty", "give the path of a file")
	}
	source, err := a.absolute(file)
	if err != nil {
		return reply{}, err
	}
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	added, err := r.opened.Attach(ctx, path, source, name)
	found, _ := resultOf(added, err)
	var rep reply
	rep.notices, rep.hints = r.finished(found.Checkout, found.Rebase, true)
	if err == nil {
		rep.out = render.Value(added.Link)
	}
	return r.finish(ctx, rep, err, nil)
}
