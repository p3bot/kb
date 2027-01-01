package cli

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docindex"
	"github.com/p3bot/x/doc/docstore"

	"github.com/p3bot/kb/internal/render"
)

// documentFields are the listing fields that come from the document itself, and
// builtinFields those that any row may hold.
var (
	documentFields = []string{"address", "id", "title", "name", "path", "modified", "author"}
	builtinFields  = []string{docformat.FieldCreated, docformat.FieldChanged, docformat.FieldOrder, docformat.FieldAliases}
)

const listingHelp = `Fields are address, id, title, name, path, modified, author, created, changed,
order, aliases, and any field in the schema of a store read. The default is
address,title.`

// listingFlags are the flags of a command that prints a page of documents.
type listingFlags struct {
	limit   int
	next    string
	fields  []string
	refresh bool
}

func (f *listingFlags) register(cmd *cobra.Command, limit int) {
	cmd.Flags().IntVar(&f.limit, "limit", limit, "Most rows to print")
	cmd.Flags().StringVar(&f.next, "next", "", "Continue a listing from the token its last page gave")
	cmd.Flags().StringSliceVar(&f.fields, "fields", nil, "Fields to print, comma-separated")
	refreshFlag(cmd, &f.refresh)
}

func (f *listingFlags) paging() (docstore.Paging, error) {
	if f.limit < 1 {
		return docstore.Paging{}, fault.CodeInvalidArgument.New(fmt.Sprintf("--limit %d prints no rows", f.limit), "give a limit of 1 or more")
	}
	return docstore.Paging{Limit: f.limit, Cursor: f.next}, nil
}

func (a *app) newListCmd() *cobra.Command {
	var flags listingFlags
	var recursive bool
	cmd := &cobra.Command{
		Use:   "list [<store>:[<dir>]]",
		Short: "List the documents of a directory",
		Long: `List a directory's subdirectories, each ending in /, then its documents in their
order, as tab-separated values with no header. With no argument, list the top
of every store of documents.

A directory exists while it holds a document at any depth; any other is
NOT_FOUND. The top of an empty store lists nothing.

` + listingHelp,
		Example: `  kb list
  kb list acme:designs --fields address,title,status
  kb list acme: --recursive --limit 100`,
		Args: arguments(nil, "<store>:<dir>"),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			req := docstore.ListRequest{Recursive: recursive}
			if len(args) > 0 {
				if args[0] == "" {
					return reply{}, fault.CodeInvalidArgument.New("the directory is empty", "give store:dir or store:, or leave the argument out to list every store")
				}
				req.Dir = directory(args[0])
			}
			return a.list(ctx, req, flags)
		}),
	}
	cmd.Flags().BoolVar(&recursive, "recursive", false, "List every document below the directory, and no directories")
	flags.register(cmd, 25)
	return cmd
}

func (a *app) newSearchCmd() *cobra.Command {
	var flags listingFlags
	var from []string
	cmd := &cobra.Command{
		Use:   "search <terms>...",
		Short: "Search the text of documents",
		Long: `Search the stores of documents for every one of the words given, best match
first, as tab-separated values with no header. The words are plain text, with no query
operators.

` + listingHelp,
		Example: `  kb search login token expiry
  kb search retry policy --store acme --fields address,summary`,
		Args: func(_ *cobra.Command, args []string) error {
			if strings.TrimSpace(strings.Join(args, " ")) == "" {
				return fault.CodeInputRequired.New("kb search needs <terms>", "run kb search <terms>, with the words to find")
			}
			return nil
		},
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			return a.search(ctx, docstore.SearchRequest{Terms: strings.Join(args, " "), Stores: from}, flags)
		}),
	}
	cmd.Flags().StringArrayVar(&from, "store", nil, "Search only this store; repeat it for more")
	flags.register(cmd, 10)
	return cmd
}

// directory returns a directory as docstore takes it, without the "/" that a
// listing prints after one.
func directory(text string) string {
	if docaddress.Classify(text) != docaddress.KindAddress {
		return text
	}
	if dir, ok := strings.CutSuffix(text, "/"); ok && !strings.HasSuffix(dir, ":") {
		return dir
	}
	return text
}

func (a *app) list(ctx context.Context, req docstore.ListRequest, flags listingFlags) (reply, error) {
	var err error
	if req.Paging, err = flags.paging(); err != nil {
		return reply{}, err
	}
	r, err := a.openReading(flags.refresh)
	if err != nil {
		return reply{}, err
	}
	found, err := r.opened.List(ctx, req)
	page, _ := resultOf(found, err)
	return r.listing(ctx, page, err, flags.fields, covers(req.Dir))
}

func (a *app) search(ctx context.Context, req docstore.SearchRequest, flags listingFlags) (reply, error) {
	var err error
	if req.Paging, err = flags.paging(); err != nil {
		return reply{}, err
	}
	r, err := a.openReading(flags.refresh)
	if err != nil {
		return reply{}, err
	}
	found, err := r.opened.Search(ctx, req)
	carried, _ := resultOf(found, err)
	page := docstore.Page[docstore.Entry]{
		Page:    docindex.Page[docstore.Entry]{Offset: carried.Offset, Total: carried.Total, Next: carried.Next},
		Notices: carried.Notices,
	}
	for _, d := range carried.Items {
		page.Items = append(page.Items, docstore.Entry{Store: d.Store, Address: d.Address, Document: &d})
	}
	return r.listing(ctx, page, err, flags.fields, req.Stores)
}

// listing is the reply for a page of cover's documents, or for err.
func (r *reading) listing(ctx context.Context, page docstore.Page[docstore.Entry], err error, fields, cover []string) (reply, error) {
	r.ownKind = true
	r.add(page.Notices)
	if hasCode(err, fault.CodeCursorInvalid) {
		err = withFix(err, "run the same command without --next")
	}
	if err != nil {
		return r.finish(ctx, reply{}, err, cover)
	}
	selected, notices, err := r.columns(ctx, fields, cover)
	if err != nil {
		return r.finish(ctx, reply{notices: notices}, err, cover)
	}
	names := selected.Names()
	rowFields := slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(documentFields, name) })
	for _, e := range page.Items {
		undecoded := rowFields && e.Document != nil && e.Document.RowError != ""
		if undecoded {
			notices = append(notices, render.Noticef(render.TokenIncomplete, "the metadata of %s cannot be read, so its fields are empty: %s",
				documentName(e.Address, e.Document.ID), e.Document.RowError))
		}
		if undecoded || slices.Contains(names, "address") {
			r.named = append(r.named, e.Store)
		}
	}
	return r.finish(ctx, reply{
		out:     output.NewTable(selected, page.Items, listedFields),
		notices: notices,
		hints:   []string{render.PageHint(page.Offset, len(page.Items), page.Total, page.Next)},
	}, nil, cover)
}

// leftOut reports whether the read answered without st.
func (r *reading) leftOut(st docstore.Store) bool {
	return slices.ContainsFunc(r.found, func(n docstore.Notice) bool { return n.LeftOut && n.Store.Key == st.Key })
}

// columns returns the fields to print. The schemas of the stores are read only
// for a name that is not fixed. A store that was left out has no rows, so the fields
// it may declare do not count.
func (r *reading) columns(ctx context.Context, requested, cover []string) (output.Selection, []render.Notice, error) {
	accepted := slices.Concat(documentFields, builtinFields)
	unknown := func() []string {
		var out []string
		for _, name := range requested {
			if name = strings.TrimSpace(name); !slices.Contains(accepted, name) {
				out = append(out, name)
			}
		}
		return out
	}
	var notices []render.Notice
	if len(unknown()) > 0 {
		read, err := r.covered(ctx, cover)
		if err != nil {
			return output.Selection{}, nil, err
		}
		for _, st := range read {
			if r.leftOut(st) {
				continue
			}
			schema, unusable, err := r.schema(ctx, st.AddressName)
			if err != nil {
				return output.Selection{}, nil, err
			}
			if unusable != nil {
				notices = append(notices, schemaUnknown(st.AddressName, unusable))
			}
			for _, f := range schema {
				if !slices.Contains(accepted, f.Name) {
					accepted = append(accepted, f.Name)
				}
			}
		}
		undeclared := unknown()
		if len(undeclared) == 0 {
			notices = nil
		} else if len(notices) > 0 {
			accepted = append(accepted, slices.DeleteFunc(undeclared, func(name string) bool { return name == "" })...)
		}
	}
	selected, err := render.Fields(requested, []string{"address", "title"}, accepted)
	return selected, notices, err
}

func listedFields(e docstore.Entry) map[string]any {
	if e.Document == nil {
		address := ""
		if e.Address != (docaddress.Address{}) {
			address = e.Address.String() + "/"
		}
		return map[string]any{"address": address, "name": path.Base(e.Dir) + "/", "path": e.Dir + "/"}
	}
	d := e.Document
	cells := make(map[string]any, len(d.Row)+len(documentFields))
	for name, value := range d.Row {
		cells[name] = render.Field(value)
	}
	cells["address"] = documentName(e.Address, d.ID)
	cells["id"] = d.ID
	cells["title"] = d.Title
	cells["name"] = d.Name
	cells["path"] = d.Path
	cells["modified"] = render.Time(d.Modified)
	cells["author"] = d.Author
	return cells
}
