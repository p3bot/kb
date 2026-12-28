package cli

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"

	"github.com/p3bot/kb/internal/render"
)

// breakRow commits a row that does not decode for a document.
func (l *library) breakRow(store, id string) {
	l.t.Helper()
	row, err := docformat.RowPath(id)
	if err != nil {
		l.t.Fatal(err)
	}
	commitFile(l.machine, l.dirs[store], row, "status: \"draft\" & string\n")
}

// times replaces every time in text, and each order key.
func times(text string) string {
	text = regexp.MustCompile(`\d{4}-\d\d-\d\dT[0-9:.]+(Z|[+-]\d\d:\d\d)`).ReplaceAllString(text, "TIME")
	return regexp.MustCompile(`(?m)^order\t\S+$`).ReplaceAllString(text, "order\tKEY")
}

func TestMetaGet(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:doc", "# The doc\n", docstore.FieldValue{Field: "status", Value: "draft"}, docstore.FieldValue{Field: "summary", Value: "two\nlines"})
	must(l.docs.MetaAdd(ctx, docstore.Input{Text: "acme:doc"}, "tags", "x", "y"))(t)
	l.attach("acme:doc", "b.svg", "<svg/>")
	l.attach("acme:doc", "a.txt", "")
	for _, from := range []string{"beta:z", "acme:m"} {
		l.add(from, "# From\n")
		must(l.docs.MetaAdd(ctx, docstore.Input{Text: from}, "related", id))(t)
	}

	want := "address\tacme:doc\nid\t" + id + "\ntitle\tThe doc\n" +
		"created\tTIME\nchanged\tTIME\norder\tKEY\naliases\t\nmodified\tTIME\nauthor\tTest\n" +
		"status\tdraft\nsummary\ttwo lines\ntags\tx,y\nrelated\t\n" +
		"attachment\ta.txt,0,text/plain\nattachment\tb.svg,6,image/svg+xml\nrelated (incoming)\tacme:m,beta:z\n"
	got := l.run("meta", "get", "acme:doc")
	if times(got.stdout) != want || got.stderr != "" || got.exit != 0 {
		t.Errorf("meta get = %+v\nwant %q", got, want)
	}
	has(t, l.run("meta", "get", "acme:do"), "resolved: acme:doc\n")

	for field, value := range map[string]string{
		"address": "acme:doc\n", "id": id + "\n", "title": "The doc\n", "author": "Test\n",
		"status": "draft\n", "summary": "two\nlines\n", "tags": "x\ny\n", "related": "", "aliases": "",
	} {
		l.want(value, "", "meta", "get", id, field)
	}
	if got := l.run("meta", "get", id, "modified"); times(got.stdout) != "TIME\n" {
		t.Errorf("modified = %+v", got)
	}
	l.want("\n", "", "meta", "get", "acme:m", "status")

	for _, name := range []string{"nosuch", "attachment", "related (incoming)", "path"} {
		has(t, l.fails("INVALID_ARGUMENT", 2, "meta", "get", "acme:doc", name),
			"Accepted: address, id, title, modified, author, created, changed, order, aliases, status, summary, tags, related\n")
	}
	l.fails("INVALID_ARGUMENT", 2, "meta", "get", "acme:doc", "")
	l.fails("INVALID_ARGUMENT", 2, "meta", "get", "acme:doc", "--staged")
	l.fails("INVALID_ARGUMENT", 2, "meta", "get", "acme@v1:doc")
	l.fails("NOT_FOUND", 3, "meta", "get", "acme:nosuch")
	l.fails("INPUT_REQUIRED", 2, "meta", "get")
}

func TestMetaGetStaged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n", docstore.FieldValue{Field: "status", Value: "draft"}, docstore.FieldValue{Field: "summary", Value: "old"})
	l.checkout("acme:doc")
	in := docstore.Input{Text: "acme:doc"}
	l.set("acme:doc", "status", "accepted")
	must(l.docs.MetaUnset(ctx, in, "summary"))(t)
	must(l.docs.MetaAdd(ctx, in, "tags", "x", "y"))(t)

	got := l.run("meta", "get", "acme:doc")
	if want := "status\tdraft  (staged: accepted)\nsummary\told  (staged removal)\ntags\t(staged: x,y)\nrelated\t\n"; !strings.Contains(got.stdout, want) || got.exit != 0 {
		t.Errorf("meta get = %+v, want %q in it", got, want)
	}
	has(t, got, "live_checkout: ")

	for _, test := range []struct{ field, committed, staged, notice string }{
		{"status", "draft\n", "accepted\n", "staged: the next checkin sets status to accepted\n"},
		{"summary", "old\n", "\n", "staged: the next checkin removes summary\n"},
		{"tags", "", "x\ny\n", "staged: the next checkin sets tags to x,y\n"},
	} {
		plain, staged := l.run("meta", "get", "acme:doc", test.field), l.run("meta", "get", "acme:doc", test.field, "--staged")
		if plain.stdout != test.committed || staged.stdout != test.staged || plain.exit+staged.exit != 0 {
			t.Errorf("%s = %+v, and staged %+v", test.field, plain, staged)
		}
		has(t, plain, test.notice)
		has(t, staged, test.notice)
	}
	got = l.run("meta", "get", "acme:doc", "title", "--staged")
	hasNot(t, got, "staged:")
	if got.stdout != "Doc\n" {
		t.Errorf("title = %+v", got)
	}
}

func TestMetaGetNew(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := must(l.docs.Create(context.Background(), "acme:doc", docstore.FieldValue{Field: "status", Value: "draft"}))(t).ID
	got := l.run("meta", "get", id)
	has(t, got, "new: document "+id+" has no address until its checkin\n", "live_checkout: ")
	hasNot(t, got, "acme:doc")
	if !strings.HasPrefix(got.stdout, "address\t"+id+"\nid\t"+id+"\ntitle\t\n") || !strings.Contains(got.stdout, "\nstatus\t(staged: draft)\n") ||
		strings.Contains(got.stdout, "acme:doc") || got.exit != 0 {
		t.Errorf("meta get = %+v", got)
	}
	for args, want := range map[string]string{
		"status": "\n", "status --staged": "draft\n", "summary": "\n", "tags": "", "related --staged": "", "order": "\n", "aliases": "", "address": id + "\n",
	} {
		if got := l.run(append([]string{"meta", "get", id}, strings.Fields(args)...)...); got.stdout != want || got.exit != 0 {
			t.Errorf("%s = %+v, want %q", args, got, want)
		}
	}
	has(t, l.failsNoted("INVALID_ARGUMENT", 2, "meta", "get", id, "nosuch"), "summary, tags, related")
}

func TestMetaGetUnknownSchema(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", "# Doc\n")
	row, err := docformat.RowPath(id)
	if err != nil {
		t.Fatal(err)
	}
	commitFile(l.machine, l.dirs["acme"], row, "zeta: 3\ntags: [\"x\", \"y\"]\norder: \"a0\"\n")
	hasNot(t, l.run("meta", "get", "acme:doc"), "incomplete:")
	l.want("3\n", "", "meta", "get", "acme:doc", "zeta")

	commitFile(l.machine, l.dirs["acme"], "config.cue", "name: 1\n")
	const why = "incomplete: the schema of store acme is not known: STORE_CONFIG_INVALID: "
	got := l.run("meta", "get", "acme:doc")
	has(t, got, why)
	if !strings.HasSuffix(got.stdout, "author\tT\nzeta\t3\ntags\tx,y\norder\ta0\n") || got.exit != 0 {
		t.Errorf("meta get = %+v", got)
	}
	for field, want := range map[string]string{"zeta": "3\n", "tags": "x\ny\n", "title": "Doc\n", "aliases": "", "created": "\n", "nosuch": "\n"} {
		got := l.run("meta", "get", "acme:doc", field)
		has(t, got, why)
		if got.stdout != want || got.exit != 0 {
			t.Errorf("%s = %+v, want %q", field, got, want)
		}
	}
}

func TestMissingConfig(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n", docstore.FieldValue{Field: "status", Value: "draft"})
	removeFile(l.machine, l.dirs["acme"], "config.cue")
	for want, args := range map[string][]string{
		"draft\n":      {"meta", "get", "acme:doc", "status"},
		"\n":           {"meta", "get", "acme:doc", "nosuch"},
		"Doc\tdraft\n": {"list", "--fields", "title,status"},
	} {
		got := l.run(args...)
		has(t, got, "incomplete: the schema of store acme is not known: STORE_CONFIG_MISSING: ", "; fix: ")
		if got.stdout != want || got.exit != 0 {
			t.Errorf("kb %v = %+v, want %q", args, got, want)
		}
	}
}

func TestMetaGetUndecodedRow(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.breakRow("acme", l.add("acme:doc", "# Doc\n", docstore.FieldValue{Field: "status", Value: "draft"}))
	for _, test := range []struct{ field, want string }{{"", "status\t\n"}, {"status", "\n"}, {"tags", ""}, {"created", "\n"}, {"legacy", "\n"}} {
		args := []string{"meta", "get", "acme:doc"}
		if test.field != "" {
			args = append(args, test.field)
		}
		got := l.run(args...)
		has(t, got, "incomplete: the document's metadata cannot be read")
		if got.exit != 0 || (test.field == "" && !strings.Contains(got.stdout, test.want)) || (test.field != "" && got.stdout != test.want) {
			t.Errorf("kb %v = %+v", args, got)
		}
	}
}

// metadata is docstore whose MetaGet gives m.
type metadata struct {
	stub
	m docstore.Metadata
}

func (s metadata) MetaGet(context.Context, docstore.Input) (docstore.Metadata, error) {
	return s.m, nil
}

func TestMetaGetPartial(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	m := docstore.Metadata{
		Attachments:  []docstore.AttachmentInfo{{Name: "a.png", MediaType: "image/png"}},
		BackLinks:    []docstore.BackLinks{{Field: "related", Documents: []docstore.DocumentRef{{ID: "bcdefghjkm"}}}},
		BackLinksErr: errors.New("index store beta: damaged"),
		Live:         &docstore.LiveCheckout{Path: "/agents/doc.md"},
		LiveErr:      errors.New("no answer"),
	}
	m.Store, m.Document = st, &docstore.Document{Store: st, ID: "abcdefghjk"}
	k := newMachine(t)
	k.open = func(docstore.Options) (stores, error) { return metadata{m: m}, nil }
	got := k.run("meta", "get", "abcdefghjk")
	has(t, got, "incomplete: links from some stores may be missing: index store beta: damaged\n",
		"live_checkout: the document is being edited at /agents/doc.md", "is not known: no answer\n")
	if !strings.HasSuffix(got.stdout, "attachment\ta.png,,image/png\nrelated (incoming)\tbcdefghjkm\n") || got.exit != 0 {
		t.Errorf("meta get = %+v", got)
	}
	hasNot(t, k.run("meta", "get", "abcdefghjk", "title"), "links from")
}

func TestFieldLines(t *testing.T) {
	t.Parallel()
	list := docformat.StringListValue("x")
	for name, test := range map[string]struct {
		field docstore.MetaField
		value docformat.Value
		want  int
	}{
		"declared list with no value":      {docstore.MetaField{Name: "tags", Type: docformat.FieldList}, docformat.Value{}, 0},
		"declared text beside a list":      {docstore.MetaField{Name: "a", Type: docformat.FieldText, StagedValue: list}, docformat.Value{}, 1},
		"undeclared, whose staged is list": {docstore.MetaField{Name: "a", StagedValue: list}, docformat.Value{}, 0},
		"undeclared with nothing":          {docstore.MetaField{Name: "a"}, docformat.Value{}, 1},
		"text holding a list":              {docstore.MetaField{Name: "a", Type: docformat.FieldText}, list, 1},
		"empty list":                       {docstore.MetaField{Name: "a"}, docformat.ListValue(), 0},
	} {
		if got := fieldLines(test.field, test.value); len(got) != test.want {
			t.Errorf("%s = %q, want %d lines", name, []string(got), test.want)
		}
	}
	if got := render.Field(docformat.Value{}); got != "" {
		t.Errorf("no value = %q", got)
	}
}
