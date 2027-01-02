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
	var tree bool
	cmd := &cobra.Command{
		Use:   "list [<filter>]",
		Short: "List documents and directories, or find them by name or id",
		Long: `List the stores, directories, and documents that a filter matches, as
tab-separated values with no header. With no filter, list the top of every store
of documents.

kb list finds by address or full id, and kb search by content. A filter with a
store looks at one level, like a path, and one without a store searches every
level of every store:

  <store>:<dir>/    what is in the directory; <store>: is the top of the store
  <store>:<prefix>  the names at that level that start with the prefix
  <id>              the document with the full id
  <text>            the names that contain the text; /<text> matches only the
                    start of a name, and <text>/ only directories

Case is ignored, and no character is a pattern. End a directory in / to list it:
without the /, a longer name that starts the same matches too.

Each row has a full address, which ends in / for a directory and in : for a
store. When the only match is a store or a directory, its contents are listed in
its place. A filter that matches nothing is NOT_FOUND, and an empty store lists
nothing.

Rows go store by store, in the order of the store's tree: in each directory the
subdirectories by name, then the documents in their order. With --tree, each
directory or store listed is followed by everything below it, as full addresses
and not as a drawn tree.

` + listingHelp,
		Example: `  kb list acme:designs/ --fields address,title,status
  kb list login
  kb list acme: --tree --limit 100`,
		Args: arguments(nil, "<filter>"),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			req := docstore.ListRequest{Tree: tree}
			if len(args) > 0 {
				if args[0] == "" {
					return reply{}, fault.CodeInvalidArgument.New("the filter is empty",
						"give store:dir/, store:, a full id, or part of a name, or leave the filter out to list the top of every store")
				}
				req.Filter = args[0]
			}
			return a.list(ctx, req, flags)
		}),
	}
	cmd.Flags().BoolVar(&tree, "tree", false, "List everything below each match, one full address per row")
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

// filterCoverage returns the stores that docstore reads for a filter of kb list.
func filterCoverage(filter string) coverage {
	if store, _, named := strings.Cut(filter, ":"); named {
		return coverage{names: []string{store}}
	}
	// An id is looked up in the stores of every kind.
	return coverage{ownKind: docaddress.Classify(filter) != docaddress.KindID}
}

func (a *app) list(ctx context.Context, req docstore.ListRequest, flags listingFlags) (reply, error) {
	var err error
	if req.Paging, err = flags.paging(); err != nil {
		return reply{}, err
	}
	r, err := a.openRefreshable(flags.refresh, filterCoverage(req.Filter))
	if err != nil {
		return reply{}, err
	}
	found, err := r.opened.List(ctx, req)
	page, _ := resultOf(found, err)
	return r.listing(ctx, page, otherTool(err), flags.fields)
}

func (a *app) search(ctx context.Context, req docstore.SearchRequest, flags listingFlags) (reply, error) {
	var err error
	if req.Paging, err = flags.paging(); err != nil {
		return reply{}, err
	}
	r, err := a.openRefreshable(flags.refresh, coverage{names: req.Stores, ownKind: true})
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
		page.Items = append(page.Items, docstore.Entry{Kind: docstore.EntryDocument, Store: d.Store, Address: d.Address, Document: &d})
	}
	return r.listing(ctx, page, err, flags.fields)
}

// listing is the reply for a page of entries, or for err.
func (r *reading) listing(ctx context.Context, page docstore.Page[docstore.Entry], err error, fields []string) (reply, error) {
	r.add(page.Notices)
	if hasCode(err, fault.CodeCursorInvalid) {
		err = withFix(err, "run the same command without --next")
	}
	if err != nil {
		return r.finish(ctx, reply{}, err)
	}
	selected, notices, err := r.columns(ctx, fields)
	if err != nil {
		return r.finish(ctx, reply{notices: notices}, err)
	}
	names := selected.Names()
	rowFields := slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(documentFields, name) })
	for _, e := range page.Items {
		undecoded := rowFields && e.Document != nil && e.Document.RowError != ""
		if undecoded {
			notices = append(notices, render.Noticef(render.TokenIncomplete, "the metadata of %s cannot be read, so its fields are empty: %s",
				documentName(e.Address, e.Document.ID), e.Document.RowError))
		}
		// The name of a store is its address too.
		if undecoded || slices.Contains(names, "address") || e.Kind == docstore.EntryStore && slices.Contains(names, "name") {
			r.named = append(r.named, e.Store)
		}
	}
	return r.finish(ctx, reply{
		out:     output.NewTable(selected, page.Items, listedFields),
		notices: notices,
		hints:   []string{render.PageHint(page.Offset, len(page.Items), page.Total, page.Next)},
	}, nil)
}

// leftOut reports whether the read answered without st.
func (r *reading) leftOut(st docstore.Store) bool {
	return slices.ContainsFunc(r.found, func(n docstore.Notice) bool { return n.LeftOut && n.Store.Key == st.Key })
}

// columns returns the fields to print. The schemas of the stores are read only
// for a name that is not fixed, and only of kb's own kind, since only their
// documents are rows. A store that was left out has no rows, so the fields
// it may declare do not count.
func (r *reading) columns(ctx context.Context, requested []string) (output.Selection, []render.Notice, error) {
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
		read, err := r.covered(ctx, coverage{names: r.cover.names, ownKind: true})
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
	switch e.Kind {
	case docstore.EntryStore:
		return map[string]any{"address": e.Address.String(), "name": e.Address.String()}
	case docstore.EntryDirectory:
		address := ""
		if e.Address != (docaddress.Address{}) {
			address = e.Address.String() + "/"
		}
		return map[string]any{"address": address, "name": path.Base(e.Dir) + "/", "path": e.Dir + "/"}
	case docstore.EntryDocument:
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
