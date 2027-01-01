package cli

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/render"
)

// exactHelp says what the <document> of a command that changes one may be.
const exactHelp = `<document> is an address, store:path; a full id; or an alias. A fragment of a
path is refused, so that no other document is changed by mistake.`

// writeHelp says where a change to metadata goes.
const writeHelp = `The change is one commit. When the document is checked out on this machine, the
change is staged in that checkout instead, and its checkin commits it.`

// stdinHelp says how a value is read from stdin.
const stdinHelp = `A value of - is read from stdin, once in a command. All of stdin is one value,
less one line ending at its end.`

const itemsHelp = `Commas separate the items of a list or relation field; line breaks never do.
Whitespace around an item is removed. Quote a list with spaces after its commas.`

func (a *app) newMetaSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <document> <field> <value>",
		Short: "Set a field that holds one value",
		Long: `Set a text or enum field of a document, and print the document's address. An
empty value is refused: kb meta unset clears a field.

` + writeHelp + `

` + stdinHelp + `

` + exactHelp,
		Example: `  kb meta set acme:designs/login status accepted
  kb meta set acme:designs/login summary - < summary.txt`,
		Args: arguments([]string{"<document>", "<field>", "<value>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			values, err := a.values(ctx, args[2:], false, "; to clear the field, run "+command("meta", "unset").Expand(gitlock.Literal(args[0]), gitlock.Literal(args[1])))
			if err != nil {
				return reply{}, err
			}
			return a.change(ctx, args[0], args[1], func(s stores, in docstore.Input) (docstore.Written, error) {
				return s.MetaSet(ctx, in, args[1], values[0])
			})
		}),
	}
}

func (a *app) newMetaUnsetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unset <document> <field>",
		Short: "Clear a field that holds one value, or that is no longer declared",
		Long: `Remove the value of a text or enum field of a document, and print the document's
address. A value whose field the store's schema no longer declares is removed too,
whatever its type.

` + writeHelp + `

` + exactHelp,
		Example: `  kb meta unset acme:designs/login summary
  kb meta unset acme:designs/login status`,
		Args: arguments([]string{"<document>", "<field>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.change(ctx, args[0], args[1], func(s stores, in docstore.Input) (docstore.Written, error) {
				return s.MetaUnset(ctx, in, args[1])
			})
		}),
	}
}

func (a *app) newMetaAddCmd() *cobra.Command {
	return a.newItemsCmd("add", false, "Add items to a list", `Add items to a list or relation field of a document, in one change, and print the
document's address. An item that the field holds is left as it is. An item of a
relation is the address, full id, or alias of a document of any kind, such as a
ticket, and is saved as its id.

`+itemsHelp+`
Give one value or more. An empty item is refused.`, `  kb meta add acme:designs/login tags auth,api
  kb meta add acme:designs/login tags auth api
  kb meta add acme:designs/login related acme:designs/session`, stores.MetaAdd)
}

func (a *app) newMetaRemoveCmd() *cobra.Command {
	return a.newItemsCmd("remove", true, "Remove items from a list", `Remove items from a list or relation field of a document, in one change, and
print the document's address. An item that the field does not hold is ignored. An
item of a relation is the address, full id, or alias of a document; one that is
gone is removed by the id that the field holds.

`+itemsHelp+`
Give one value or more. An empty part of a value that holds a comma is refused. A
value that is the exact text of an item the field holds removes that item alone,
and is not split.`, `  kb meta remove acme:designs/login tags auth,api
  kb meta remove acme:designs/login related k7m2p9x4qa`, stores.MetaRemove)
}

// newItemsCmd returns a command that changes the items of a field with write.
// takesEmpty is as in values.
func (a *app) newItemsCmd(verb string, takesEmpty bool, short, long, example string, write func(stores, context.Context, docstore.Input, string, ...string) (docstore.Written, error)) *cobra.Command {
	return &cobra.Command{
		Use:   verb + " <document> <field> <value>...",
		Short: short,
		Long: long + `

` + writeHelp + `

` + stdinHelp + `

` + exactHelp,
		Example: example,
		Args:    arguments([]string{"<document>", "<field>", "<value>..."}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			values, err := a.values(ctx, args[2:], takesEmpty, "")
			if err != nil {
				return reply{}, err
			}
			return a.change(ctx, args[0], args[1], func(s stores, in docstore.Input) (docstore.Written, error) {
				return write(s, ctx, in, args[1], values...)
			})
		}),
	}
}

func (a *app) newOrderCmd() *cobra.Command {
	var before, after string
	var first, last bool
	cmd := &cobra.Command{
		Use:   "order <document>",
		Short: "Change where a document is listed",
		Long: `Change where a document is listed in its directory, and print its address. Give
one of --before, --after, --first, and --last. The document given to --before or
--after must be in the same directory.

` + writeHelp + `

` + exactHelp,
		Example: `  kb order acme:designs/login --first
  kb order acme:designs/login --after acme:designs/overview`,
		Args: arguments([]string{"<document>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			var places []docstore.Place
			if before != "" {
				places = append(places, docstore.Place{Rank: docstore.RankBefore, Target: docstore.Input{Text: before}})
			}
			if after != "" {
				places = append(places, docstore.Place{Rank: docstore.RankAfter, Target: docstore.Input{Text: after}})
			}
			if first {
				places = append(places, docstore.Place{Rank: docstore.RankFirst})
			}
			if last {
				places = append(places, docstore.Place{Rank: docstore.RankLast})
			}
			const fix = "give one of --before <document>, --after <document>, --first, and --last"
			switch len(places) {
			case 0:
				return reply{}, fault.CodeInputRequired.New("kb order needs the place to list the document at", fix)
			case 1:
			default:
				return reply{}, fault.CodeInvalidArgument.New("kb order was given more than one place", fix)
			}
			place := places[0]
			if place.Target.Text != "" {
				place.Target = a.input(ctx, place.Target.Text)
			}
			return a.change(ctx, args[0], "order", func(s stores, in docstore.Input) (docstore.Written, error) {
				return s.Order(ctx, in, place)
			})
		}),
	}
	cmd.Flags().StringVar(&before, "before", "", "List it just before this document")
	cmd.Flags().StringVar(&after, "after", "", "List it just after this document")
	cmd.Flags().BoolVar(&first, "first", false, "List it first")
	cmd.Flags().BoolVar(&last, "last", false, "List it last")
	return cmd
}

func (a *app) newMoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "move <document> <store>:<dir>/<name>",
		Short: "Rename a document, or move it to another directory",
		Long: `Give a document a new address in the same store, in one commit, and print that
address. Its id, attachments, and metadata go with it. In another directory it is
listed last, and kb order places it.

The old address no longer names the document. Its id does, wherever it moves.

A document that is checked out on this machine cannot be moved.

` + exactHelp,
		Example: `  kb move acme:designs/login acme:designs/sign-in
  kb move acme:designs/login acme:archive/login`,
		Args: arguments([]string{"<document>", "<store>:<dir>/<name>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			r, err := a.openReading(false)
			if err != nil {
				return reply{}, err
			}
			moved, err := r.opened.Move(ctx, a.input(ctx, args[0]), args[1], nil)
			found, _ := resultOf(moved, err)
			rep, err := r.wrote(found.Written, "", err)
			return r.finish(ctx, rep, err, nil)
		}),
	}
}

func (a *app) newDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "delete <document> --force",
		Short: "Delete a document",
		Long: `Delete a document with its attachments and metadata, in one commit, and print the
address it had. kb cannot undo this: only the history of the store's repository
then holds the document. Documents whose metadata still names it are listed in a
referenced_by: notice, each with its kind and title.

A document that is checked out on this machine cannot be deleted.

` + exactHelp,
		Example: `  kb delete acme:notes/scratch --force
  kb delete k7m2p9x4qa --force`,
		Args: arguments([]string{"<document>"}),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if !force {
				return reply{}, fault.CodeInputRequired.New("kb delete needs --force, since kb cannot undo a delete",
					"if the document is to go, run "+vocabulary().Delete.Expand(gitlock.Literal(args[0])))
			}
			return a.delete(ctx, args[0])
		}),
	}
	cmd.Flags().BoolVar(&force, "force", false, "Confirm the delete")
	return cmd
}

func (a *app) delete(ctx context.Context, document string) (reply, error) {
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	deleted, err := r.opened.Delete(ctx, a.input(ctx, document))
	found, _ := resultOf(deleted, err)
	rep, err := r.wrote(found.Written, "", err)
	if len(found.ReferencedBy) > 0 {
		names, described := make([]string, len(found.ReferencedBy)), make([]string, len(found.ReferencedBy))
		for i, d := range found.ReferencedBy {
			names[i] = documentName(d.Address, d.ID)
			described[i] = names[i] + " (" + d.Kind + ")"
			if d.Title != "" {
				described[i] = names[i] + " (" + d.Kind + " " + strconv.Quote(d.Title) + ")"
			}
		}
		slices.Sort(described)
		rep.notices = append(rep.notices, render.Noticef(render.TokenReferencedBy, "metadata still names the deleted document, by its id %s, in %s",
			found.ID, strings.Join(described, ", ")))
		if listErr := r.nameAll(ctx, names); listErr != nil {
			err = errors.Join(err, listErr)
		}
	}
	if found.BackLinksErr != nil {
		rep.notices = append(rep.notices, render.Noticef(render.TokenIncomplete, "documents of some stores that still name the deleted one may be missing: %v", found.BackLinksErr))
	}
	return r.finish(ctx, rep, err, nil)
}

// change is the reply of a command that changes one field of a document with
// write.
func (a *app) change(ctx context.Context, document, field string, write func(stores, docstore.Input) (docstore.Written, error)) (reply, error) {
	r, err := a.openReading(false)
	if err != nil {
		return reply{}, err
	}
	done, err := write(r.opened, a.input(ctx, document))
	found, _ := resultOf(done, err)
	rep, err := r.wrote(found, field, err)
	return r.finish(ctx, rep, err, nil)
}

// wrote returns what a one-shot write that ended with done and err prints, and
// the error to print after it. field is the one that a staged change is to.
func (r *reading) wrote(done docstore.Written, field string, err error) (reply, error) {
	r.add(done.Notices)
	name := documentName(done.Address, done.ID)
	var rep reply
	switch {
	case done.Outcome == docstore.WriteCommitted:
		rep.notices = append(rep.notices, render.Noticef(render.TokenCommitted, "%s", render.Commit(done.Commit)))
		rep.interrupted = "the change is committed, so do not run the command again"
	case done.Outcome == docstore.WriteStaged:
		text := field
		if done.Live != nil {
			text += ", in the checkout at " + done.Live.Path
		}
		rep.notices = append(rep.notices, render.Noticef(render.TokenStaged, "%s", text))
		rep.interrupted = "the change is staged, so do not run the command again"
	case done.Outcome == docstore.WriteUnchanged && err == nil:
		rep.notices = append(rep.notices, render.Noticef(render.TokenUnchanged, "the command changed nothing"))
	default:
		return reply{}, otherTool(withoutResult(err))
	}
	rep.out = render.Value(name)
	if done.New {
		rep.notices = append(rep.notices, neverCheckedIn(done.ID))
	}
	if done.Address != (docaddress.Address{}) {
		r.named = append(r.named, done.Store)
	}
	return rep, err
}

// withoutResult drops from err the result of an operation that changed nothing,
// which docstore gives only to say what the error is about.
func withoutResult(err error) error {
	if err == nil {
		return nil
	}
	return fault.WithResult(err, nil)
}

// values returns the values given to a metadata command, with the one given as
// "-" read from stdin. An empty value is refused, since a failed command before a
// pipe or in a substitution leaves one, and emptyFix is added to the fix.
// takesEmpty accepts one given as an argument, for a command that removes an
// empty item that a list holds.
func (a *app) values(ctx context.Context, given []string, takesEmpty bool, emptyFix string) ([]string, error) {
	errEmpty := func(message string) error {
		return fault.CodeInvalidArgument.New(message, "check the command that gives the value"+emptyFix)
	}
	if !takesEmpty && slices.Contains(given, "") {
		return nil, errEmpty("a value is empty")
	}
	at := slices.Index(given, "-")
	if at < 0 {
		return given, nil
	}
	if slices.Contains(given[at+1:], "-") {
		return nil, fault.CodeInvalidArgument.New("- is given more than once, and stdin holds one value", "give - once, and each other value as an argument")
	}
	text, err := readAll(ctx, a.sys.stdin)
	if err != nil {
		return nil, err
	}
	value := withoutLineEnding(string(text))
	if value == "" {
		return nil, errEmpty("the value read from stdin is empty")
	}
	out := slices.Clone(given)
	out[at] = value
	return out, nil
}

// withoutLineEnding drops one line ending from the end of text.
func withoutLineEnding(text string) string {
	for _, ending := range []string{"\r\n", "\n", "\r"} {
		if rest, ok := strings.CutSuffix(text, ending); ok {
			return rest
		}
	}
	return text
}
