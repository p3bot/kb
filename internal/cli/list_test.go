package cli

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/p3bot/x/doc/docstore"
)

func TestList(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:readme", "# Read me\n")
	l.add("acme:designs/store", "# Store\tdesign\n")
	l.add("acme:designs/old/lock", "# Lock\n")
	l.add("beta:notes", "# Notes\n")

	l.want("acme:designs/\t\nacme:readme\tRead me\nbeta:notes\tNotes\n", "", "list")
	l.want("beta:notes\tNotes\n", "", "list", "beta:")
	const designs = "acme:designs/old/\t\nacme:designs/store\tStore design\n"
	l.want(designs, "", "list", "acme:designs")
	l.want(designs, "", "list", "acme:designs/")
	l.want("acme:readme\nacme:designs/store\nacme:designs/old/lock\n", "", "list", "acme:", "--recursive", "--fields", "address")
	l.want("designs/\tdesigns/\t\nreadme\t"+id+"-readme.md\tTest\n", "", "list", "acme:", "--fields", "name,path,author")

	for _, dir := range []string{"/", "acme:/", "acme:designs//", "designs", "./designs", "", "acme@v1:designs"} {
		l.fails("INVALID_ARGUMENT", 2, "list", dir)
	}
	for _, args := range [][]string{{"list", "--limit", "0"}, {"search", "x", "--limit=-1"}, {"list", "--next", ""}, {"search", "x", "--store", "acme", "--store", ""}} {
		l.fails("INVALID_ARGUMENT", 2, args...)
	}
	l.fails("NOT_FOUND", 3, "list", "nosuch:")
	l.fails("NOT_FOUND", 3, "search", "x", "--store", "nosuch", "--fields", "nosuch")
}

func TestListMissingDirectory(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "empty")
	l.add("acme:a/login", "# Login\n")

	for dir, fix := range map[string]string{
		"acme:nothere":       "run kb list acme: to",
		"acme:M":             "run kb list acme: to",
		"acme:a/nope/deeper": "run kb list acme:a to",
		"acme:a/login":       "run kb get acme:a/login to",
		"acme:a/login/":      "run kb get acme:a/login to",
		"empty:nothere":      "run kb list empty: to",
	} {
		has(t, l.fails("NOT_FOUND", 3, "list", dir), "Fix:  "+fix)
		has(t, l.fails("NOT_FOUND", 3, "list", dir, "--recursive"), "Fix:  "+fix)
	}
}

func TestListEmptyStores(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.want("", "", "list")
	l.want("", "", "list", "--recursive")
	l.want("", "", "list", "acme:")
	l.want("", "", "list", "acme:", "--recursive")
}

var nextToken = regexp.MustCompile(`^Showing (\d+-\d+ of \d+) \(--next (\S+)\)\n$`)

func TestPaging(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		l.add("acme:dir/"+name, "shared word\n")
	}
	for _, args := range [][]string{{"list", "acme:dir"}, {"search", "shared"}} {
		whole := l.run(append(args, "--fields", "address")...)
		var pages strings.Builder
		var shown []string
		at := append(append([]string{}, args...), "--fields", "address", "--limit", "2")
		for range 3 {
			got := l.run(at...)
			pages.WriteString(got.stdout)
			m := nextToken.FindStringSubmatch(got.stderr)
			if m == nil {
				shown = append(shown, got.stderr)
				break
			}
			shown = append(shown, m[1])
			at = append(append([]string{}, args...), "--fields", "address", "--limit", "2", "--next", m[2])
		}
		if pages.String() != whole.stdout || strings.Count(whole.stdout, "\n") != 5 || strings.Join(shown, "|") != "1-2 of 5|3-4 of 5|Showing 5-5 of 5\n" {
			t.Errorf("kb %v: pages %q of %q, showing %q", args, pages.String(), whole.stdout, shown)
		}
	}

	token := nextToken.FindStringSubmatch(l.run("list", "acme:dir", "--limit", "2").stderr)[2]
	if got := l.run("list", "acme:dir/", "--next", token); got.exit != 0 || strings.Count(got.stdout, "\n") != 3 {
		t.Errorf("list acme:dir/ = %+v, want the rest of acme:dir", got)
	}
	for _, args := range [][]string{{"list", "acme:"}, {"list", "acme:dir", "--recursive"}, {"search", "shared"}} {
		has(t, l.fails("CURSOR_INVALID", 5, append(args, "--next", token)...), "Fix:  run the same command without --next\n")
	}
}

func TestDefaultLimits(t *testing.T) {
	t.Parallel()
	var asked any
	m := withStub(t, stub{asked: func(v any) { asked = v }})
	m.want("", "", "list")
	if req, ok := asked.(docstore.ListRequest); !ok || req.Limit != 25 {
		t.Errorf("list asked for %+v", asked)
	}
	m.want("", "", "search", "a", "b c", "--store", "x", "--store", "y")
	if req, ok := asked.(docstore.SearchRequest); !ok || req.Limit != 10 || req.Terms != "a b c" || strings.Join(req.Stores, ",") != "x,y" {
		t.Errorf("search asked for %+v", asked)
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.add("acme:designs/lock-order", "# Lock order\n")
	l.add("beta:notes", "# Notes\n\nOn the lock.\n")
	l.want("acme:designs/lock-order\tLock order\nbeta:notes\tNotes\n", "", "search", "lock")
	l.want("beta:notes\tNotes\n", "", "search", "lock", "--store", "beta")
	for _, terms := range [][]string{{"lock-order"}, {"designs/lock-order"}, {`"lock`, `order"`}, {"order", "lock"}} {
		l.want("acme:designs/lock-order\n", "", append([]string{"search", "--fields", "address"}, terms...)...)
	}
	for _, terms := range []string{"acme:designs/lock-order", `lock"`, "lock*", "NOT lock (", "---", "'"} {
		if got := l.run("search", "--", terms); got.exit != 0 || strings.Contains(got.stderr, "Error") {
			t.Errorf("search %q = %+v", terms, got)
		}
	}
	l.want("", "", "search", "--", "--!")
	l.fails("INPUT_REQUIRED", 2, "search")
	l.fails("INPUT_REQUIRED", 2, "search", "", " \t")
}

func TestListFields(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:a", "# A\n", docstore.FieldValue{Field: "status", Value: "draft"})
	other := l.add("acme:b", "# B\n")
	if _, err := l.docs.MetaAdd(context.Background(), docstore.Input{Text: "acme:b"}, "tags", "x", "y"); err != nil {
		t.Fatal(err)
	}
	l.want(id+"\tdraft\t\n"+other+"\t\tx,y\n", "", "list", "--fields", "id,status,tags")
	if got := l.run("list", "acme:", "--fields", "created, order,aliases,modified,author"); got.exit != 0 || got.stderr != "" ||
		!regexp.MustCompile(`(?m)^20\S+\t\S+\t\t20\S+\tTest$`).MatchString(got.stdout) {
		t.Errorf("got %+v, want the fields every row may hold", got)
	}
	has(t, l.fails("INVALID_FIELDS", 2, "list", "--fields", "colour"),
		"Accepted: address, id, title, name, path, modified, author, created, changed, order, aliases, status, summary, tags, related\n")

	// Only the schemas of the stores covered count.
	commitFile(l.machine, l.dirs["beta"], "config.cue", documentConfig+"name: \"beta\"\nfields: colour: type: \"text\"\n")
	l.want("\n\n", "", "list", "--fields", "colour")
	l.want("", "", "list", "beta:", "--fields", "colour")
	l.fails("INVALID_FIELDS", 2, "list", "acme:", "--fields", "colour")
	l.fails("INVALID_FIELDS", 2, "search", "a", "--store", "acme", "--fields", "colour")
	l.fails("INVALID_FIELDS", 2, "list", "beta:", "--fields", "status")

	// A schema that is not known could declare any name.
	commitFile(l.machine, l.dirs["beta"], "config.cue", documentConfig+"name: \"beta\"\nfields: 1\n")
	l.want("draft\n\n", "", "list", "--fields", "status")
	got := l.run("list", "acme:", "--fields", "status")
	hasNot(t, got, "incomplete:")
	got = l.run("list", "--fields", "address,colour")
	has(t, got, "incomplete: the schema of store beta is not known: STORE_CONFIG_INVALID: ")
	if got.stdout != "acme:a\t\nacme:b\t\n" || got.exit != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestUndecodedRows(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:bad", "# Bad\n", docstore.FieldValue{Field: "status", Value: "draft"})
	l.add("acme:good", "# Good\n")
	l.breakRow("acme", id)
	// A document with no order key that can be read comes last.
	l.want("acme:good\tGood\nacme:bad\tBad\n", "", "list")
	hasNot(t, l.run("list", "--fields", "title,created", "--limit", "1"), "incomplete:")
	for _, args := range [][]string{{"list", "--fields", "title,status"}, {"list", "acme:", "--fields", "title,created"}, {"search", "bad", "--fields", "title,order"}} {
		got := l.run(args...)
		if !strings.Contains(got.stdout, "Bad\t\n") || got.exit != 0 {
			t.Errorf("kb %v = %+v", args, got)
		}
		if strings.Count(got.stderr, "incomplete: ") != 1 {
			t.Errorf("kb %v: stderr %q, want one incomplete notice", args, got.stderr)
		}
		has(t, got, "incomplete: the metadata of acme:bad cannot be read")
	}
}

func TestListOfAStoreNameAlone(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	got := l.fails("INVALID_ARGUMENT", 2, "list", "foo")
	_, fix, _ := strings.Cut(got.stderr, "Fix:")
	if !strings.Contains(fix, "store:path") || strings.Contains(fix, " id") || strings.Contains(fix, "alias") {
		t.Errorf("fix %q, want one that names only store:path", fix)
	}
}
