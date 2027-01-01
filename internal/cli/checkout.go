package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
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

// checkoutHelp says what the <path> of a checkout may be.
const checkoutHelp = `<path> is any path in the checkout's directory, such as the file that kb checkout
or kb create printed. kb checkout with no argument lists this machine's checkouts.`

var checkoutFields = []string{"address", "id", "state", "age", "path"}

func (a *app) newCheckoutCmd() *cobra.Command {
	var fields []string
	cmd := &cobra.Command{
		Use:   "checkout [<document>]",
		Short: "Copy a document to edit, or list this machine's checkouts",
		Long: `Copy a document and its attachments to a directory of their own, and print the
path of the document's file. Edit the files there, then save them with
kb checkin <path> or drop them with kb discard <path>. Where the store's policy is
exclusive, the document is locked until then.

` + documentHelp + `

With no argument, list this machine's checkouts of documents and of store
configs, oldest first, as tab-separated values with no header: ` + strings.Join(checkoutFields, ", ") + `. The state is one of:
  unfinished  its files are not complete: it is starting, or failed to start
  stale       it lost its lock, or another checkout took its place
  missing     no file has its document's name, or its config.cue is gone; its directory
              may still hold other files
  unknown     whether it is stale could not be checked; treat it as live
  new         its document was never checked in
  live        none of these
Whatever its state, another session may hold a checkout: discard only one that this
session made, or that the user says to discard.`,
		Example: `  kb checkout acme:designs/login
  kb checkout
  kb checkout --fields address,state,path`,
		Args: arguments(nil, "<document>"),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			switch {
			case len(args) == 0:
				return a.checkouts(ctx, fields)
			case args[0] == "":
				return reply{}, fault.CodeInvalidArgument.New("the document is empty", "name a document, or leave the argument out to list this machine's checkouts")
			case fields != nil:
				return reply{}, fault.CodeInvalidArgument.New("--fields is for the listing of checkouts, and a document was given",
					"drop --fields, or drop the document to list this machine's checkouts")
			}
			return a.checkout(ctx, args[0])
		}),
	}
	cmd.Flags().StringSliceVar(&fields, "fields", nil, "Fields to list, comma-separated")
	return cmd
}

func (a *app) newStoreConfigCheckoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "checkout <store>",
		Short: "Copy a store's config.cue to edit",
		Long: `Copy a store's config.cue, valid or not, and print the path of the copy. Edit it,
then save it with kb checkin <path> or drop it with kb discard <path>. The store's
name and kind cannot change.`,
		Example: `  kb store config checkout acme
  kb store config checkout docs`,
		Args: arguments([]string{"<store>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			r, err := a.openReading(false)
			if err != nil {
				return reply{}, err
			}
			made, err := r.opened.CheckoutConfig(ctx, args[0])
			return r.checkedOut(ctx, made, nil, err)
		}),
	}
}

func (a *app) checkout(ctx context.Context, document string) (reply, error) {
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	made, err := r.opened.Checkout(ctx, a.input(ctx, document))
	return r.checkedOut(ctx, made, nil, otherTool(err))
}

// checkedOut is the reply of a command that made a checkout with metadata staged
// in the fields staged, or failed with err.
func (r *reading) checkedOut(ctx context.Context, made docstore.Checkout, staged []string, err error) (reply, error) {
	found, _ := resultOf(made, err)
	r.add(found.Notices)
	if err != nil {
		return r.finish(ctx, reply{}, err, nil)
	}
	name := r.checkoutName(made.CheckoutInfo)
	about := name
	if made.ByFragment {
		about += ", found by a fragment"
	}
	if made.Policy != "" {
		about += ", policy " + string(made.Policy)
	}
	notices := []render.Notice{render.Noticef(render.TokenCheckedOut, "%s", about)}
	if made.New {
		notices = append(notices, neverCheckedIn(made.ID))
	}
	if len(staged) > 0 {
		notices = append(notices, stagedFields(name, staged))
	}
	return r.finish(ctx, reply{
		out:     render.Value(made.Path),
		notices: notices,
		hints:   []string{"To save it, run " + vocabulary().Checkin.Expand(gitlock.Literal(made.Path))},
	}, nil, nil)
}

// checkoutName is how output names what a checkout edits. A store's config.cue
// has a label that no command takes as an address.
func (r *reading) checkoutName(c docstore.CheckoutInfo) string {
	if c.Config || c.Address != (docaddress.Address{}) {
		r.named = append(r.named, c.Store)
	}
	if c.Config {
		return c.Store.AddressName + ":.config"
	}
	return documentName(c.Address, c.ID)
}

// neverCheckedIn says why the document id is not named by an address.
func neverCheckedIn(id string) render.Notice {
	return render.Noticef(render.TokenNew, "document %s has no address until its checkin", id)
}

// stagedFields says that metadata of the document name waits for a checkin.
// fields is empty when their names are not known.
func stagedFields(name string, fields []string) render.Notice {
	return render.Noticef(render.TokenStaged, "the next checkin commits the %s; %s shows the values",
		stagedMetadata(fields), vocabulary().MetaGet.Expand(gitlock.Literal(name)))
}

func stagedMetadata(fields []string) string {
	if len(fields) == 0 {
		return "staged metadata"
	}
	return "staged metadata " + strings.Join(fields, ", ")
}

func (a *app) checkouts(ctx context.Context, fields []string) (reply, error) {
	selected, err := render.Fields(fields, checkoutFields, checkoutFields)
	if err != nil {
		return reply{}, err
	}
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	listed, err := r.opened.ListCheckouts(ctx)
	if err != nil {
		return reply{}, err
	}
	var notices []render.Notice
	rows := make([]map[string]any, len(listed))
	for i, c := range listed {
		state := checkoutState(c)
		row := map[string]any{"address": "", "id": c.ID, "state": state, "age": duration.Format(c.Age), "path": c.Path}
		if c.New {
			notices = append(notices, neverCheckedIn(c.ID))
		} else if c.Config || c.Address != (docaddress.Address{}) {
			row["address"] = r.checkoutName(c.CheckoutInfo)
		}
		if state == stateUnknown {
			notices = append(notices, render.Noticef(render.TokenIncomplete,
				"whether the checkout at %s is stale is not known, so treat it as live: %v", c.Path, c.StaleErr))
		}
		if c.KindErr != nil {
			notices = append(notices, render.Noticef(render.TokenIncomplete,
				"the checkout at %s cannot be checked in until this is settled, and a discard works but deletes the edit: %s", c.Path, render.Reason(withCode(c.KindErr))))
		}
		rows[i] = row
	}
	if !slices.Contains(selected.Names(), "address") {
		r.named = nil
	}
	out := output.NewTable(selected, rows, func(row map[string]any) map[string]any { return row })
	return r.finish(ctx, reply{out: out, notices: notices}, nil, nil)
}

// stateUnknown is the state of a checkout that may be stale.
const stateUnknown = "unknown"

// checkoutState is the first state that applies to c.
func checkoutState(c docstore.CheckoutStatus) string {
	switch {
	case c.Unfinished:
		return "unfinished"
	case c.Stale:
		return "stale"
	case c.Missing:
		return "missing"
	case c.StaleErr != nil:
		return stateUnknown
	case c.New:
		return "new"
	}
	return "live"
}

// checkoutPath returns the argument that names a checkout as an absolute path. A
// document is refused, since only the path tells one checkout from another.
func (a *app) checkoutPath(text string) (string, error) {
	fix := "run " + vocabulary().Checkouts.Expand() + " for the paths of this machine's checkouts"
	if text == "" {
		return "", fault.CodeInvalidArgument.New("the path of the checkout is empty", fix)
	}
	if kind := docaddress.Classify(text); kind == docaddress.KindAddress || kind == docaddress.KindID {
		return "", fault.CodeInvalidArgument.New(fmt.Sprintf("%q names a document, not the path of a checkout", text), fix)
	}
	return a.absolute(text)
}

// absolute resolves path against the working directory.
func (a *app) absolute(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	dir, err := a.sys.getwd()
	if err != nil {
		return "", fmt.Errorf("%s is relative, and the working directory is not known: %w", path, err)
	}
	return filepath.Join(dir, path), nil
}
