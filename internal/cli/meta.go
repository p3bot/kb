package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"

	"github.com/p3bot/kb/internal/render"
)

func (a *app) newMetaCmd() *cobra.Command {
	return group("meta", "Read and change a document's metadata", `  kb meta get acme:designs/login
  kb meta set acme:designs/login status accepted`,
		a.newMetaGetCmd(), a.newMetaSetCmd(), a.newMetaUnsetCmd(), a.newMetaAddCmd(), a.newMetaRemoveCmd())
}

func (a *app) newMetaGetCmd() *cobra.Command {
	var staged, refresh bool
	cmd := &cobra.Command{
		Use:   "get <document> [<field>]",
		Short: "Print a document's metadata, or one field of it",
		Long: `Print a document's metadata as label-value pairs: its address, id, and title;
its dates, order, aliases, and author; the fields of its store's schema; then
its attachments, each as name,size,type. A value that a checkout on this machine
has staged is shown beside the committed one.

Then each linked document has a line of its own, as address,kind,title. One that
this document links to, or that a staged change links to, has the label
<field> (outgoing), and one that links to it <field> (incoming). A linked document
can be of any kind. An id alone, with no kind or title, is in no store on this
machine, unless an incomplete: notice names it.

With a field, print only its committed value, exactly, with one line for each
item of a list. A staged: notice tells of a staged change, and --staged prints
the value that the next checkin would leave.

` + documentHelp,
		Example: `  kb meta get acme:designs/login
  kb meta get acme:designs/login status
  kb meta get acme:designs/login status --staged`,
		Args: arguments([]string{"<document>"}, "<field>"),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) {
			if len(args) > 1 {
				if args[1] == "" {
					return reply{}, fault.CodeInvalidArgument.New("the field is empty", "name a field, or leave the argument out to print them all")
				}
				return a.metaGet(ctx, args[0], refresh, false, func(r *reading, m docstore.Metadata) (reply, error) {
					return r.metaField(ctx, m, args[1], staged)
				})
			}
			if staged {
				return reply{}, fault.CodeInvalidArgument.New("--staged needs a field",
					"name a field, or drop --staged: the full output already shows staged values")
			}
			return a.metaGet(ctx, args[0], refresh, true, func(r *reading, m docstore.Metadata) (reply, error) { return r.metaAll(ctx, m) })
		}),
	}
	cmd.Flags().BoolVar(&staged, "staged", false, "Print the field as the next checkin would leave it")
	refreshFlag(cmd, &refresh)
	return cmd
}

// metaGet replies with what show makes of a document's metadata. links reports
// that show prints the document's back-links.
func (a *app) metaGet(ctx context.Context, document string, refresh, links bool, show func(*reading, docstore.Metadata) (reply, error)) (reply, error) {
	r, err := a.openReading(refresh)
	if err != nil {
		return reply{}, err
	}
	cover := covers(document)
	m, err := r.opened.MetaGet(ctx, a.input(ctx, document))
	found, _ := resultOf(m, err)
	r.add(found.Notices)
	if err != nil {
		return r.finish(ctx, reply{}, otherTool(err), cover)
	}
	switch {
	case links && !m.New && m.Document.ID != "":
		// Its back-links were read from every store.
		cover = nil
	case !links && cover != nil:
		// docstore reads the back-links all the same.
		r.dependOnly(m.Store)
	}
	notices := r.document(m.Resolution, m.Live, m.LiveErr)
	if m.ConfigErr != nil {
		notices = append(notices, schemaUnknown(m.Store.AddressName, m.ConfigErr))
	}
	if m.Document.RowError != "" {
		notices = append(notices, render.Noticef(render.TokenIncomplete, "the document's metadata cannot be read, so its fields are empty: %s", m.Document.RowError))
	}
	shown, err := show(r, m)
	shown.notices = append(notices, shown.notices...)
	return r.finish(ctx, shown, err, cover)
}

// metaLabels are the labels of one value that are not fields of the row.
var metaLabels = []string{"address", "id", "title", "modified", "author"}

func metaLabel(m docstore.Metadata, label string) string {
	switch label {
	case "address":
		return documentName(m.Address, m.Document.ID)
	case "id":
		return m.Document.ID
	case "title":
		return m.Document.Title
	case "modified":
		return render.Time(m.Document.Modified)
	case "author":
		return m.Document.Author
	}
	return ""
}

func (r *reading) metaAll(ctx context.Context, m docstore.Metadata) (reply, error) {
	var out render.Pairs
	label := func(name string) { out = append(out, [2]string{name, metaLabel(m, name)}) }
	field := func(f docstore.MetaField) { out = append(out, [2]string{f.Name, besideStaged(f)}) }
	label("address")
	label("id")
	label("title")
	// Without a schema the row's fields are one list, in the order stored.
	if m.ConfigErr == nil {
		for _, name := range builtinFields {
			f, _ := heldField(m, name)
			field(f)
		}
	}
	label("modified")
	label("author")
	for _, f := range m.Fields {
		if m.ConfigErr != nil || !slices.Contains(builtinFields, f.Name) {
			field(f)
		}
	}

	attachments := slices.Clone(m.Attachments)
	slices.SortStableFunc(attachments, func(a, b docstore.AttachmentInfo) int { return strings.Compare(a.Name, b.Name) })
	for _, att := range attachments {
		size := ""
		if att.Size != nil {
			size = strconv.FormatInt(*att.Size, 10)
		}
		out = append(out, [2]string{"attachment", att.Name + "," + size + "," + att.MediaType})
	}

	outgoing, linked, notices := outgoingLinks(m)
	out = append(out, outgoing...)

	links := slices.Clone(m.BackLinks)
	slices.SortFunc(links, func(a, b docstore.BackLinks) int { return cmp.Compare(a.Field, b.Field) })
	if !m.New {
		r.named = append(r.named, m.Store)
	}
	for _, l := range links {
		docs := slices.Clone(l.Documents)
		slices.SortFunc(docs, func(a, b docstore.DocumentRef) int {
			return cmp.Compare(documentName(a.Address, a.ID), documentName(b.Address, b.ID))
		})
		for _, d := range docs {
			linked = append(linked, documentName(d.Address, d.ID))
			out = append(out, [2]string{l.Field + " (incoming)", linkedDocument(d)})
		}
	}

	if m.LinksErr != nil {
		notices = append(notices, render.Noticef(render.TokenIncomplete, "links from some stores may be missing: %v", m.LinksErr))
	}
	if err := r.nameAll(ctx, linked); err != nil {
		return reply{notices: notices}, err
	}
	return reply{out: out, notices: notices}, nil
}

// linkedDocument is one end of a link, with the title last because it can hold a
// comma.
func linkedDocument(d docstore.DocumentRef) string {
	return documentName(d.Address, d.ID) + "," + d.Kind + "," + d.Title
}

// outgoingLinks returns a line for each document that m names, committed or
// staged, the names they print, and a notice for each id that may be of a document
// in a store that could not be read.
func outgoingLinks(m docstore.Metadata) (out render.Pairs, names []string, notices []render.Notice) {
	var unknown []string
	for _, f := range m.Fields {
		var seen []string
		for _, l := range slices.Concat(f.Links, f.StagedLinks) {
			if slices.Contains(seen, l.ID) {
				continue
			}
			seen = append(seen, l.ID)
			names = append(names, documentName(l.Address, l.ID))
			out = append(out, [2]string{f.Name + " (outgoing)", linkedDocument(l.DocumentRef)})

			// A document that was found has a kind, even where its path has no address.
			cause := l.Err
			if cause == nil && l.Kind == "" {
				cause = m.LinksErr
			}
			if cause != nil && !slices.Contains(unknown, l.ID) {
				unknown = append(unknown, l.ID)
				notices = append(notices, render.Noticef(render.TokenIncomplete, "whether document %s exists is not known, since some store could not be read: %v", l.ID, cause))
			}
		}
	}
	return out, names, notices
}

// besideStaged is a field's committed value, with the staged change beside it.
func besideStaged(f docstore.MetaField) string {
	value := render.Field(f.Value)
	if !f.Staged {
		return value
	}
	change := "(staged: " + render.Field(f.StagedValue) + ")"
	if f.StagedValue.Kind() == 0 {
		change = "(staged removal)"
	}
	if value == "" {
		return change
	}
	return value + "  " + change
}

// heldField returns the field name of the row or of its staged changes, or an
// empty field and false.
func heldField(m docstore.Metadata, name string) (docstore.MetaField, bool) {
	i := slices.IndexFunc(m.Fields, func(f docstore.MetaField) bool { return f.Name == name })
	if i < 0 {
		return docstore.MetaField{Name: name}, false
	}
	return m.Fields[i], true
}

func (r *reading) metaField(ctx context.Context, m docstore.Metadata, name string, staged bool) (reply, error) {
	if slices.Contains(metaLabels, name) {
		if name == "address" && !m.New {
			r.named = append(r.named, m.Store)
		}
		return reply{out: render.Lines{metaLabel(m, name)}}, nil
	}
	f, notices, err := r.findField(ctx, m, name)
	if err != nil {
		return reply{notices: notices}, err
	}
	value := f.Value
	if f.Staged {
		change := "sets " + name + " to " + render.Field(f.StagedValue)
		if f.StagedValue.Kind() == 0 {
			change = "removes " + name
		}
		notices = append(notices, render.Noticef(render.TokenStaged, "the next checkin %s", change))
		if staged {
			value = f.StagedValue
		}
	}
	return reply{out: fieldLines(f, value), notices: notices}, nil
}

// findField returns the field that name means, which may have no value. A name
// that is no field is refused, unless the store's schema or the document's row
// is not known, as kb then does not know every field.
func (r *reading) findField(ctx context.Context, m docstore.Metadata, name string) (docstore.MetaField, []render.Notice, error) {
	f, held := heldField(m, name)
	if held || slices.Contains(builtinFields, name) || m.ConfigErr != nil || m.Document.RowError != "" {
		return f, nil, nil
	}
	accepted := slices.Concat(metaLabels, builtinFields)
	add := func(name string) {
		if !slices.Contains(accepted, name) {
			accepted = append(accepted, name)
		}
	}
	if m.New {
		// Only the staged fields of such a document are known here.
		schema, unusable, err := r.schema(ctx, m.Store.AddressName)
		if err != nil {
			return f, nil, err
		}
		if unusable != nil {
			return f, []render.Notice{schemaUnknown(m.Store.AddressName, unusable)}, nil
		}
		if spec, ok := schema.Lookup(name); ok {
			f.Type = spec.Type
			return f, nil, nil
		}
		for _, spec := range schema {
			add(spec.Name)
		}
	}
	for _, held := range m.Fields {
		add(held.Name)
	}
	return f, nil, fault.CodeInvalidArgument.New(fmt.Sprintf("the document has no field %q", name),
		"name one of the accepted fields").WithValidValues(accepted...).WithCause(errNoField)
}

// fieldLines is value, one of f's, on lines of its own: one for a scalar, even
// with no value, and one for each item of a list.
func fieldLines(f docstore.MetaField, value docformat.Value) render.Lines {
	list := value.Kind() == docformat.KindList
	if value.Kind() == 0 {
		list = isListField(f)
	}
	if list {
		return render.FieldItems(value)
	}
	return render.Lines{render.Field(value)}
}

// isListField reports whether f holds a list. A field that nothing declares is
// what its other value is.
func isListField(f docstore.MetaField) bool {
	switch f.Type {
	case docformat.FieldList, docformat.FieldRelation:
		return true
	case docformat.FieldText, docformat.FieldEnum:
		return false
	}
	if slices.Contains(builtinFields, f.Name) {
		return f.Name == docformat.FieldAliases
	}
	return f.Value.Kind() == docformat.KindList || f.StagedValue.Kind() == docformat.KindList
}
