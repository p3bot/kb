package cli

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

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
	l.want("acme:designs/old/\t\nacme:designs/store\tStore design\n", "", "list", "acme:designs/")
	l.want("designs/\tdesigns/\t\nreadme\t"+id+"-readme.md\tTest\n", "", "list", "acme:", "--fields", "name,path,author")

	for _, filter := range []string{"acme:/", "acme:designs//", "./designs", "~", "", "acme@v1:designs"} {
		l.fails("INVALID_ARGUMENT", 2, "list", filter)
	}
	got := l.fails("INVALID_ARGUMENT", 2, "list", "")
	has(t, got, "Error: the filter is empty\n", "leave the filter out")
	hasNot(t, got, "the directory")
	has(t, l.fails("INVALID_ARGUMENT", 2, "list", "acme:designs", "--recursive"), "unknown flag: --recursive")
	for _, args := range [][]string{{"list", "--limit", "0"}, {"search", "x", "--limit=-1"}, {"list", "--next", ""}, {"search", "x", "--store", "acme", "--store", ""}} {
		l.fails("INVALID_ARGUMENT", 2, args...)
	}
	l.fails("NOT_FOUND", 3, "list", "nosuch:")
	l.fails("NOT_FOUND", 3, "search", "x", "--store", "nosuch", "--fields", "nosuch")
}

// plans is a library whose names share parts, and the id of acme:readme.
func plans(t *testing.T) (*library, string) {
	t.Helper()
	l := newLibrary(t, "acme", "beta-docs")
	for _, address := range []string{
		"acme:designs/api/tokens", "acme:designs/old-plan", "acme:designs-old/login",
		"acme:plans/build-order", "acme:plans/rollout", "beta-docs:notes/acme-login",
	} {
		l.add(address, "text\n")
	}
	return l, l.add("acme:readme", "text\n")
}

func TestListFilter(t *testing.T) {
	t.Parallel()
	l, id := plans(t)
	for _, test := range []struct{ args, want string }{
		{"acme:designs", "acme:designs/ acme:designs-old/"},
		{"acme:designs/", "acme:designs/api/ acme:designs/old-plan"},
		{"acme:designs/o", "acme:designs/old-plan"},
		{"acme:p", "acme:plans/build-order acme:plans/rollout"},
		{"plan", "acme:designs/old-plan acme:plans/"},
		{"PLAN", "acme:designs/old-plan acme:plans/"},
		{"/login", "acme:designs-old/login"},
		{"acme", "acme: beta-docs:notes/acme-login"},
		{"beta", "beta-docs:notes/"},
		{id, "acme:readme"},
		{"acme:designs --tree", "acme:designs/ acme:designs/api/ acme:designs/api/tokens acme:designs/old-plan acme:designs-old/ acme:designs-old/login"},
		{"acme:designs/ --tree", "acme:designs/api/ acme:designs/api/tokens acme:designs/old-plan"},
		{"beta --tree", "beta-docs:notes/ beta-docs:notes/acme-login"},
	} {
		args := append([]string{"list", "--fields", "address"}, strings.Fields(test.args)...)
		l.want(strings.ReplaceAll(test.want, " ", "\n")+"\n", "", args...)
	}

	// A text that matches a store, a directory, and a document.
	l.add("acme:notes/beta-login", "# Beta login\n")
	l.add("acme:beta-notes/x", "# X\n")
	l.want("acme:beta-notes/\t\nacme:notes/beta-login\tBeta login\nbeta-docs:\t\n", "", "list", "beta")
	if got := l.run("list", "acme", "--fields", "name,path"); !strings.HasPrefix(got.stdout, "acme:\t\nacme-login\t") || got.stderr != "" || got.exit != 0 {
		t.Errorf("list acme --fields name,path = %+v, want a store row with no path", got)
	}
}

func TestListFindsNothing(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "empty")
	l.add("acme:a/login", "# Login\n")
	for filter, want := range map[string]string{
		"acme:login":         `Error: no name at the top of acme starts with "login"` + "\n  Code: NOT_FOUND\n  Fix:  run kb list acme: to find the right path, or run kb list login to ",
		"acme:a/nope/deeper": "Error: no directory acme:a/nope/ exists\n  Code: NOT_FOUND\n  Fix:  run kb list acme:a/ to find the right path, or run kb list deeper to ",
		"acme:a/login/":      "Error: acme:a/login is a document, not a directory\n  Code: NOT_FOUND\n  Fix:  run kb get acme:a/login to ",
		"empty:nothere/":     "Error: no directory empty:nothere/ exists\n  Code: NOT_FOUND\n  Fix:  run kb list empty: to ",
		"zebra":              `Error: no store, directory, or document has a name that contains "zebra"` + "\n  Code: NOT_FOUND\n  Fix:  run kb search <terms> to ",
		"benchmarks":         `Error: no document has the id "benchmarks", and no store`,
	} {
		for _, flags := range [][]string{nil, {"--tree"}} {
			if got := l.fails("NOT_FOUND", 3, append([]string{"list", filter}, flags...)...); !strings.HasPrefix(got.stderr, want) {
				t.Errorf("list %s %v: stderr %q, want it to start %q", filter, flags, got.stderr, want)
			}
		}
	}
}

func TestListEmptyStores(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	for _, filter := range [][]string{nil, {"acme:"}, {"acme"}} {
		for _, flags := range [][]string{nil, {"--tree"}} {
			l.want("", "", slices.Concat([]string{"list"}, filter, flags)...)
		}
	}
}

// A document that was never checked in is known here by its id alone.
func TestListOfADocumentNeverCheckedIn(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	past := l.docstoreAt(func() time.Time { return time.Now().Add(-48 * time.Hour) })
	draft := must(past.Create(context.Background(), "acme:draft"))(t)
	got := l.fails("NOT_FOUND", 3, "list", draft.ID)
	has(t, got, "was never checked in, and is being created at "+draft.Path)
	if want := l.run("get", draft.ID); got != want {
		t.Errorf("list = %+v, want what get prints, %+v", got, want)
	}
}

func TestListByAlias(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := newLibrary(t, "acme")
	l.add("acme:guide", "# Guide\n")
	must(l.docs.SetAlias(ctx, "acme", "work"))(t)
	l.want("acme:guide\tGuide\n", "", "list", "work")

	must(l.docs.InitLocal(ctx, docstore.NewLocalStore{Name: "acme", Alias: "home"}))(t)
	l.add("home:guide", "# Home\n")
	const work, home = "aliased: work is this machine's alias", "aliased: home is this machine's alias"
	for _, fields := range []string{"address", "name"} {
		got := l.run("list", "acme", "--fields", fields)
		if rows := slices.Sorted(strings.Lines(got.stdout)); !slices.Equal(rows, []string{"home:\n", "work:\n"}) || got.exit != 0 {
			t.Errorf("list acme --fields %s = %+v, want both stores", fields, got)
		}
		has(t, got, work, home)
	}
	hasNot(t, l.run("list", "acme", "--fields", "path,title"), "aliased:")
}

var nextToken = regexp.MustCompile(`^Showing (\d+-\d+ of \d+) \(--next (\S+)\)\n$`)

func TestPaging(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		l.add("acme:dir/"+name, "shared word\n")
	}
	for _, args := range [][]string{{"list", "acme:dir/"}, {"list", "acme:", "--tree"}, {"search", "shared"}} {
		whole := l.run(append(args, "--fields", "address")...)
		rows := strings.Count(whole.stdout, "\n")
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
		if pages.String() != whole.stdout || strings.Join(shown, "|") != fmt.Sprintf("1-2 of %[1]d|3-4 of %[1]d|Showing 5-%[1]d of %[1]d\n", rows) {
			t.Errorf("kb %v: pages %q of %q, showing %q", args, pages.String(), whole.stdout, shown)
		}
	}

	token := nextToken.FindStringSubmatch(l.run("list", "acme:dir/", "--limit", "2").stderr)[2]
	l.want("acme:dir/c\nacme:dir/d\nacme:dir/e\n", "Showing 3-5 of 5\n", "list", "acme:dir/", "--fields", "address", "--next", token)
	for _, args := range [][]string{{"list", "acme:"}, {"list", "acme:dir/", "--tree"}, {"list", "acme:dir"}, {"search", "shared"}} {
		has(t, l.fails("CURSOR_INVALID", 5, append(args, "--next", token)...), "Fix:  run the same command without --next\n")
	}
}

func TestDefaultLimits(t *testing.T) {
	t.Parallel()
	var asked any
	m := withStub(t, stub{asked: func(v any) { asked = v }})
	m.want("", "", "list")
	if asked != any(docstore.ListRequest{Paging: docstore.Paging{Limit: 25}}) {
		t.Errorf("list asked for %+v", asked)
	}
	for _, filter := range []string{"acme:Designs/", "acme:/", "/Plan", " a b "} {
		m.want("", "", "list", filter, "--tree")
		if asked != any(docstore.ListRequest{Filter: filter, Tree: true, Paging: docstore.Paging{Limit: 25}}) {
			t.Errorf("list %q asked for %+v, want the filter as typed", filter, asked)
		}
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
	l.want("\tdraft\n", "", "list", id, "--fields", "colour,status")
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

func TestFieldsOfTheStoreThatAFilterNames(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.add("acme:designs/login", "# Login\n")
	l.add("beta:designs/login", "# Login\n")
	commitFile(l.machine, l.dirs["beta"], "config.cue", documentConfig+"name: \"beta\"\nfields: colour: type: \"text\"\n")
	for _, prefix := range []string{"designs/", "des", ""} {
		hasNot(t, l.fails("INVALID_FIELDS", 2, "list", "acme:"+prefix, "--fields", "colour"), "colour,", ", colour")
		l.fails("INVALID_FIELDS", 2, "list", "beta:"+prefix, "--fields", "status")
		l.want("\n", "", "list", "beta:"+prefix, "--fields", "colour")
	}
	l.want("\n\n", "", "list", "login", "--fields", "colour")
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
