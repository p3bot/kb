package cli

import (
	"context"
	"crypto/rand"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/interrupt"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitlock"
)

const nothingChanged = "unchanged: the command changed nothing\n"

// head is the short id of the commit at the head of the store acme.
func (l *library) head() string {
	return gitIn(l.machine, l.dirs["acme"])("", "rev-parse", "HEAD")[:7]
}

// commitsOnce runs a write and checks that it prints address and makes one commit.
func (l *library) commitsOnce(address string, args ...string) result {
	l.t.Helper()
	return l.commitsStaged(address, "", args...)
}

// commitsStaged is commitsOnce for a write that also commits staged metadata of
// fields, as its notice lists them.
func (l *library) commitsStaged(address, fields string, args ...string) result {
	l.t.Helper()
	ending := "\n"
	if fields != "" {
		ending = ", with the staged metadata " + fields + "\n"
	}
	before := l.head()
	got := l.run(args...)
	parent := gitIn(l.machine, l.dirs["acme"])("", "rev-parse", "HEAD^")[:7]
	if got.stdout != address+"\n" || got.exit != 0 || parent != before || !strings.Contains(got.stderr, "committed: "+l.head()+ending) {
		l.t.Errorf("kb %s = %+v, want %s and one commit", strings.Join(args, " "), got, address)
	}
	return got
}

// refuses runs a command that is refused, and checks that the store acme holds
// what it held.
func (l *library) refuses(code string, exit int, args ...string) result {
	l.t.Helper()
	before := l.head()
	got := l.fails(code, exit, args...)
	if l.head() != before {
		l.t.Errorf("kb %s made a commit", strings.Join(args, " "))
	}
	return got
}

// field is the committed value of a field of acme:doc, as kb prints it.
func (l *library) field(name string) string {
	l.t.Helper()
	return l.run("meta", "get", "acme:doc", name).stdout
}

func TestMetaWrites(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:doc", "# Doc\n")
	other := l.add("acme:other", "# Other\n")
	far := l.add("beta:far", "# Far\n")

	set := []string{"meta", "set", "acme:doc", "status", "accepted"}
	l.commitsOnce("acme:doc", set...)
	before := l.commits()
	l.want("acme:doc\n", nothingChanged, set...)
	if l.commits() != before {
		t.Error("a write that changes nothing made a commit")
	}

	l.commitsOnce("acme:doc", "meta", "add", id, "tags", "x", "y", "z")
	l.commitsOnce("acme:doc", "meta", "remove", id, "tags", "y", "none", "z")
	l.want("acme:doc\n", nothingChanged, "meta", "remove", id, "tags", "y")
	l.want("acme:doc\n", nothingChanged, "meta", "add", id, "tags", "x")
	l.commitsOnce("acme:doc", "meta", "add", id, "related", "acme:other", far)
	l.commitsOnce("acme:doc", "meta", "unset", id, "status")
	for name, want := range map[string]string{"tags": "x\n", "related": other + "\n" + far + "\n", "status": "\n"} {
		if got := l.field(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	// A link whose document is gone still goes by its id.
	l.run("delete", other, "--force")
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "related", other)
	if got := l.field("related"); got != far+"\n" {
		t.Errorf("related = %q", got)
	}
}

func TestMetaWritesSplitItems(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", "# Doc\n")
	first, second := l.add("acme:first", "# First\n"), l.add("acme:second", "# Second\n")
	holds := func(field, want string) {
		t.Helper()
		if got := l.field(field); got != want {
			t.Errorf("%s = %q, want %q", field, got, want)
		}
	}
	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "tags", "a, b", "c")
	holds("tags", "a\nb\nc\n")
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "tags", "a,b")
	holds("tags", "c\n")
	l.stdin = "a,b\n"
	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "tags", "-")
	holds("tags", "c\na\nb\n")
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "tags", "-")
	holds("tags", "c\n")

	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "related", "acme:first,acme:second")
	holds("related", first+"\n"+second+"\n")
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "related", first+", acme:second")
	holds("related", "")

	l.commitsOnce("acme:doc", "meta", "set", "acme:doc", "summary", "one, two")
	holds("summary", "one, two\n")

	// An item with a comma, written outside kb, goes by its exact text.
	row := must(docformat.RowPath(id))(t)
	source := gitIn(l.machine, l.dirs["acme"])("", "show", "HEAD:.docstore/"+row)
	commitFile(l.machine, l.dirs["acme"], row, strings.Replace(source, `"c"`, `"a", "b", "a,b"`, 1)+"\n")
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "tags", "a,b")
	holds("tags", "a\nb\n")
}

func TestMetaWriteRefusals(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	commitFile(l.machine, l.dirs["acme"], "loose.md", "# Loose\n")
	draft := l.checkoutNew("acme:draft").ID
	for _, test := range []struct {
		args string
		code string
		exit int
		has  []string
	}{
		{"meta set do status draft", "NOT_FOUND", 3, []string{"kb search <terms>", "kb list"}},
		{"meta set acme:do status draft", "NOT_FOUND", 3, nil},
		{"meta set acme:doc status final", "INVALID_VALUE", 2, []string{"Accepted: draft, accepted, superseded\n"}},
		{"meta set acme:doc nosuch x", "INVALID_ARGUMENT", 2, []string{"Accepted: status, summary, tags, related\n"}},
		{"meta set acme:doc order a1", "INVALID_ARGUMENT", 2, []string{"run kb order acme:doc"}},
		{"meta set acme:doc created x", "INVALID_ARGUMENT", 2, nil},
		{"meta set acme:doc changed x", "INVALID_ARGUMENT", 2, nil},
		{"meta add acme:doc aliases x", "INVALID_ARGUMENT", 2, nil},
		{"meta set acme:doc title x", "INVALID_ARGUMENT", 2, nil},
		{"meta set acme:doc tags x", "INVALID_ARGUMENT", 2, nil},
		{"meta unset acme:doc tags", "INVALID_ARGUMENT", 2, nil},
		{"meta add acme:doc status draft", "INVALID_ARGUMENT", 2, nil},
		{"meta add acme:doc tags auth, api", "INVALID_VALUE", 2, []string{"Fix:  leave out the space after the comma or quote the list"}},
		{"meta add acme:doc tags a,,b", "INVALID_VALUE", 2, nil},
		{"meta remove acme:doc tags a,,b", "INVALID_VALUE", 2, nil},
		{"meta add acme:doc related acme:nosuch", "NOT_FOUND", 3, nil},
		{"meta add acme:doc related " + draft, "UNREGISTERED", 5, []string{"kb checkin "}},
		{"meta set acme:loose status draft", "UNREGISTERED", 5, []string{"kb checkout acme:loose"}},
		{"meta set acme@v1:doc status draft", "INVALID_ARGUMENT", 2, nil},
		{"meta set ./doc status draft", "INVALID_ARGUMENT", 2, nil},
		{"meta set acme:draft status draft", "NOT_FOUND", 3, nil},
		{"meta set acme:doc status", "INPUT_REQUIRED", 2, []string{"<value>"}},
		{"meta set acme:doc status draft accepted", "INVALID_ARGUMENT", 2, nil},
		{"meta add acme:doc tags", "INPUT_REQUIRED", 2, []string{"<value>..."}},
		{"meta remove acme:doc", "INPUT_REQUIRED", 2, nil},
		{"order acme:doc --before " + draft, "UNREGISTERED", 5, nil},
	} {
		has(t, l.refuses(test.code, test.exit, strings.Fields(test.args)...), test.has...)
	}
	l.setPolicy("readonly")
	for _, args := range []string{"meta set acme:doc status draft", "order acme:doc --last", "move acme:doc acme:new", "delete acme:doc --force"} {
		has(t, l.refuses("READONLY", 4, strings.Fields(args)...), "ask the user")
	}
}

func TestMetaValueFromStdin(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	for stdin, want := range map[string]string{
		"one\n": "one\n", "two": "two\n", "three\r\n": "three\n", "four\r": "four\n", "a\nb\n\n": "a\nb\n\n", "five\n\r": "five\n\n", "-\n": "-\n",
	} {
		l.stdin = stdin
		l.commitsOnce("acme:doc", "meta", "set", "acme:doc", "summary", "-")
		if got := l.field("summary"); got != want {
			t.Errorf("stdin %q gives %q, want %q", stdin, got, want)
		}
	}
	l.stdin = "accepted\n"
	l.commitsOnce("acme:doc", "meta", "set", "acme:doc", "status", "-")

	l.stdin = "b\r\n"
	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "tags", "a", "-", "c")
	if got := l.field("tags"); got != "a\nb\nc\n" {
		t.Errorf("tags = %q", got)
	}
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "tags", "-")

	l.stdin = "x\ny\n"
	l.refuses("INVALID_VALUE", 2, "meta", "add", "acme:doc", "tags", "-")
	has(t, l.refuses("INVALID_ARGUMENT", 2, "meta", "add", "acme:doc", "tags", "-", "z", "-"), "more than once")
	for _, stdin := range []string{"", "\n", "\r\n", "\r"} {
		l.stdin = stdin
		has(t, l.refuses("INVALID_ARGUMENT", 2, "meta", "set", "acme:doc", "status", "-"),
			"Fix:  check the command that gives the value; to clear the field, run kb meta unset acme:doc status\n")
		for _, verb := range []string{"add", "remove"} {
			has(t, l.refuses("INVALID_ARGUMENT", 2, "meta", verb, "acme:doc", "tags", "-"), "Fix:  check the command that gives the value\n")
		}
	}
}

func TestEmptyMetaValues(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", "# Doc\n")
	l.commitsOnce("acme:doc", "meta", "set", "acme:doc", "summary", "good")
	has(t, l.refuses("INVALID_ARGUMENT", 2, "meta", "set", "acme:doc", "summary", ""),
		"a value is empty", "Fix:  check the command that gives the value; to clear the field, run kb meta unset acme:doc summary\n")
	l.stdin = "x\n"
	for _, items := range [][]string{{""}, {"a", ""}, {"", "-"}} {
		has(t, l.refuses("INVALID_ARGUMENT", 2, append([]string{"meta", "add", "acme:doc", "tags"}, items...)...),
			"a value is empty", "Fix:  check the command that gives the value\n")
	}
	if summary, tags := l.field("summary"), l.field("tags"); summary != "good\n" || tags != "" {
		t.Errorf("summary = %q and tags = %q after the refusals", summary, tags)
	}

	has(t, l.refuses("INVALID_VALUE", 2, "meta", "add", "acme:doc", "tags", "a", " "), "is empty")
	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "tags", " pad ")
	if got := l.field("tags"); got != "pad\n" {
		t.Errorf("tags = %q, want the item without its whitespace", got)
	}
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "tags", "pad")

	// An empty item written outside kb can still be removed.
	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "tags", "a", "blank")
	row := must(docformat.RowPath(id))(t)
	source := gitIn(l.machine, l.dirs["acme"])("", "show", "HEAD:.docstore/"+row)
	commitFile(l.machine, l.dirs["acme"], row, strings.Replace(source, `"blank"`, `""`, 1)+"\n")
	if got := l.field("tags"); got != "a\n\n" {
		t.Fatalf("tags = %q, want an empty item", got)
	}
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "tags", "")
	if got := l.field("tags"); got != "a\n" {
		t.Errorf("tags = %q", got)
	}
}

func TestStagedWrites(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	l.add("acme:other", "# Other\n")
	path := l.path("checkout", "acme:doc")
	before := l.commits()
	staged := func(field string) string {
		return "staged: " + field + ", in the checkout at " + path + "\n"
	}
	l.want("acme:doc\n", staged("status"), "meta", "set", "acme:doc", "status", "accepted")
	l.want("acme:doc\n", nothingChanged, "meta", "set", "acme:doc", "status", "accepted")
	l.want("acme:doc\n", staged("tags"), "meta", "add", "acme:doc", "tags", "x")
	l.want("acme:doc\n", staged("order"), "order", "acme:doc", "--after", "acme:other")
	for _, args := range [][]string{{"move", "acme:doc", "acme:new"}, {"delete", "acme:doc", "--force"}} {
		has(t, l.refuses("CHECKED_OUT", 5, args...), path)
	}
	if l.commits() != before {
		t.Error("a staged change made a commit")
	}
	has(t, l.run("checkin", path), "staged metadata order, status, tags")
	if l.field("status") != "accepted\n" || l.run("list", "acme:", "--fields", "address").stdout != "acme:other\nacme:doc\n" {
		t.Error("the checkin did not commit the staged metadata")
	}
}

func TestWritesToANewDocument(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	id := l.checkoutNew("acme:draft").ID
	for _, args := range [][]string{{"meta", "set", id, "status", "draft"}, {"order", id, "--first"}} {
		got := l.run(args...)
		if got.stdout != id+"\n" || got.exit != 0 {
			t.Errorf("kb %v = %+v", args, got)
		}
		has(t, got, "staged: ", "new: document "+id+" has no address until its checkin\n")
		hasNot(t, got, "acme:")
	}
	l.refuses("NOT_FOUND", 3, "order", "acme:draft", "--first")
}

func TestOrder(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	for _, name := range []string{"a", "b", "c", "sub/z"} {
		l.add("acme:"+name, "# "+name+"\n")
	}
	for _, test := range []struct{ args, want string }{
		{"acme:c --first", "c a b"}, {"acme:c --last", "a b c"}, {"acme:c --before acme:b", "a c b"}, {"acme:a --after acme:c", "c a b"},
	} {
		l.commitsOnce(strings.Fields(test.args)[0], append([]string{"order"}, strings.Fields(test.args)...)...)
		if got := strings.Fields(strings.ReplaceAll(l.run("list", "acme:", "--fields", "name").stdout, "sub/", "")); strings.Join(got, " ") != test.want {
			t.Errorf("order %s lists %v, want %s", test.args, got, test.want)
		}
	}
	l.want("acme:c\n", nothingChanged, "order", "acme:c", "--first")
	for args, code := range map[string]string{
		"": "INPUT_REQUIRED", "--first=false": "INPUT_REQUIRED",
		"--first --last": "INVALID_ARGUMENT", "--before acme:b --after acme:c": "INVALID_ARGUMENT",
		"--before acme:sub/z": "INVALID_ARGUMENT", "--before acme:a": "INVALID_ARGUMENT",
	} {
		l.refuses(code, 2, append([]string{"order", "acme:a"}, strings.Fields(args)...)...)
	}
	l.refuses("INVALID_ARGUMENT", 2, "order", "acme:a", "--before", "")
	l.refuses("NOT_FOUND", 3, "order", "acme:a", "--before", "su")
}

// The order commands that doctor prints run as they are.
func TestDoctorOrderFixes(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	first, second := l.add("acme:a", "# A\n"), l.add("acme:b", "# B\n")
	runs := func(code, subject, command string) {
		t.Helper()
		if fix := row(t, l.run("doctor"), "warning", code, subject); !strings.Contains(fix, "run "+command) {
			t.Errorf("row %q does not contain %q", fix, command)
		}
		if got := l.run(strings.Fields(command)[1:]...); got.exit != 0 {
			t.Errorf("%s = %+v", command, got)
		}
		l.want("", healthy, "doctor")
	}

	commitFile(l.machine, l.dirs["acme"], must(docformat.MintID(rand.Reader))(t)+"-bare.md", "# Bare\n")
	runs("ROW_MISSING", "acme:bare", "kb order acme:bare --last")

	order := func(id string) (path, source, key string) {
		path = must(docformat.RowPath(id))(t)
		source = gitIn(l.machine, l.dirs["acme"])("", "show", "HEAD:.docstore/"+path)
		_, rest, _ := strings.Cut(source, "order:")
		key, _, _ = strings.Cut(rest, "\n")
		return path, source, key
	}
	_, _, held := order(first)
	path, source, key := order(second)
	commitFile(l.machine, l.dirs["acme"], path, strings.Replace(source, "order:"+key, "order:"+held, 1)+"\n")
	// Documents with one key are listed by id.
	before, after := "acme:a", "acme:b"
	if second < first {
		before, after = after, before
	}
	runs("EQUAL_ORDER_KEYS", "acme:", "kb order --after "+before+" "+after)
	l.want(before+"\n"+after+"\nacme:bare\n", "", "list", "acme:", "--fields", "address")
}

func TestMove(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:notes/doc", "# Doc\n")
	l.add("acme:taken", "# Taken\n")
	l.commitsOnce("acme:notes/new", "move", "acme:notes/doc", "acme:notes/new")
	l.commitsOnce("acme:designs/new", "move", id, "acme:designs/new")
	for _, same := range []string{id, "acme:designs/new"} {
		l.want("acme:designs/new\n", nothingChanged, "move", same, "acme:designs/new")
	}
	has(t, l.refuses("NOT_FOUND", 3, "move", "acme:notes/doc", "acme:notes/new"), "kb search", "kb list")
	l.refuses("NAME_TAKEN", 5, "move", id, "acme:taken")
	has(t, l.refuses("INVALID_ARGUMENT", 2, "move", id, "beta:new"), "a document cannot move between stores yet")
	l.refuses("INVALID_ARGUMENT", 2, "move", id, "elsewhere")
	l.refuses("INPUT_REQUIRED", 2, "move", id)
	if got := l.run("get", id); got.stdout != "# Doc\n" {
		t.Errorf("get = %+v", got)
	}
}

func TestDelete(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:doc", "# Doc\n")
	for _, from := range []string{"beta:z", "acme:m"} {
		l.add(from, "# From\n", docstore.FieldValue{Field: "related", Value: id})
	}
	for _, args := range [][]string{{}, {"--force=false"}} {
		has(t, l.refuses("INPUT_REQUIRED", 2, append([]string{"delete", "acme:doc"}, args...)...), "run kb delete acme:doc --force")
	}
	l.refuses("NOT_FOUND", 3, "delete", "do", "--force")
	got := l.commitsOnce("acme:doc", "delete", "acme:doc", "--force")
	has(t, got, "referenced_by: metadata still names the deleted document, by its id "+id+", in acme:m, beta:z\n")
	hasNot(t, got, "incomplete:")
	has(t, l.refuses("NOT_FOUND", 3, "delete", "acme:doc", "--force"), "kb search", "kb list")
	hasNot(t, l.commitsOnce("acme:m", "delete", "acme:m", "--force"), "referenced_by:")
}

func TestWritesNameAliases(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	must(l.docs.InitLocal(context.Background(), docstore.NewLocalStore{Name: "acme", Alias: "work", Schema: starterSchema()}))(t)
	id := l.add("acme:doc", "# Doc\n")
	l.add("work:from", "# From\n", docstore.FieldValue{Field: "related", Value: id})
	for _, args := range [][]string{{"meta", "set", "work:from", "status", "draft"}, {"move", "work:from", "work:to"}, {"delete", id, "--force"}, {"lock", "get", "work:to"}, {"lock", "release", "work:to", "--force"}} {
		if got := l.run(args...); got.exit != 0 || strings.Count(got.stderr, "aliased: work ") != 1 {
			t.Errorf("kb %v = %+v, want one aliased notice", args, got)
		}
	}
}

func TestWriteInputs(t *testing.T) {
	t.Parallel()
	var asked any
	m := withStub(t, stub{asked: func(v any) { asked = v }, written: docstore.Written{ID: "x", Outcome: docstore.WriteUnchanged}})
	repo := t.TempDir()
	git := gitIn(m, repo)
	git("", "init", "--quiet")
	const remote = "https://github.com/acme/kb.git"
	git("", "config", "remote.origin.url", remote)
	m.cwd = repo
	in := docstore.Input{Text: "old-1", Remote: remote}
	for _, args := range [][]string{
		{"meta", "set", "old-1", "f", "v"}, {"meta", "unset", "old-1", "f"}, {"meta", "add", "old-1", "f", "v"}, {"meta", "remove", "old-1", "f", "v"},
		{"move", "old-1", "acme:x"}, {"delete", "old-1", "--force"}, {"lock", "get", "old-1"}, {"lock", "release", "old-1", "--force"},
	} {
		asked = nil
		m.run(args...)
		if asked != in {
			t.Errorf("kb %v asked for %+v, want %+v", args, asked, in)
		}
	}
	m.run("order", "old-1", "--before", "old-2")
	if want := []docstore.Input{in, {Text: "old-2", Remote: remote}}; !reflect.DeepEqual(asked, want) {
		t.Errorf("order asked for %+v, want %+v", asked, want)
	}
}

// Outcomes that need a race or a host.
func TestWriteOutcomes(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	written := docstore.Written{Store: st, Address: must(docaddress.Parse("acme:doc"))(t), ID: "abc"}
	landed := written
	landed.Outcome, landed.Commit = docstore.WriteCommitted, "0123456789abcdef"
	unclean := fault.CodeUnknown.New("the change is committed, but not cleanly", "run kb reindex")
	moved := landed
	moved.Notices = []docstore.Notice{{Store: st, MovedFrom: docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}}}
	unchanged := written
	unchanged.Outcome = docstore.WriteUnchanged
	refs := []docstore.DocumentRef{{ID: "zzz"}}
	for name, test := range map[string]struct {
		args   string
		s      stub
		stdout string
		exit   int
		has    []string
		hasNot []string
	}{
		"committed, then failed": {
			"meta set acme:doc status x", stub{written: landed, err: carried(unclean, landed)}, "acme:doc\n", 1,
			[]string{"committed: 0123456\nError: the change is committed"}, nil,
		},
		"moved, then failed": {
			"move old acme:doc", stub{moved: docstore.Moved{Written: landed}, err: carried(unclean, docstore.Moved{Written: landed})}, "acme:doc\n", 1,
			[]string{"committed: 0123456\nError: "}, nil,
		},
		"deleted, then failed": {
			"delete acme:doc --force",
			stub{err: carried(unclean, docstore.Deleted{Written: landed, ReferencedBy: refs, BackLinksErr: unclean})}, "acme:doc\n", 1,
			[]string{"committed: 0123456\nreferenced_by: ", " in zzz\nincomplete: ", "Error: "}, nil,
		},
		"refused": {
			"meta set acme:doc status x", stub{written: written, err: carried(docstore.CodeRowConflict.New("the head changed", "run the command again"), written)}, "", 5,
			[]string{"ROW_CONFLICT", "run the command again"}, []string{"committed:", "Result:"},
		},
		"unchanged, but the lock may be held": {
			"meta set acme:doc status x", stub{err: carried(unclean, unchanged)}, "", 1, nil, []string{"unchanged:", "Result:"},
		},
		"busy": {
			"move acme:doc acme:x", stub{err: carried(gitlock.CodeLockBusy.New("locked by a command", "run the command again").WithRetryAfter("30s"), docstore.Moved{Written: written})}, "", 75,
			[]string{"LOCK_BUSY", "Retry after: 30s"}, []string{"Result:"},
		},
		"in a store that moved": {
			"meta set acme:doc status x", stub{written: moved}, "acme:doc\n", 0, []string{"committed: 0123456\nmoved: store acme moved"}, nil,
		},
	} {
		got := withStub(t, test.s).run(strings.Fields(test.args)...)
		if got.stdout != test.stdout || got.exit != test.exit {
			t.Errorf("%s: got %+v, want stdout %q and exit %d", name, got, test.stdout, test.exit)
		}
		has(t, got, test.has...)
		hasNot(t, got, test.hasNot...)
	}

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&interrupt.Error{Signal: syscall.SIGTERM})
	got := withStub(t, stub{err: carried(context.Canceled, landed)}).runContext(ctx, "meta", "set", "acme:doc", "status", "x")
	has(t, got, "INTERRUPTED", "the change is committed, so do not run the command again")
	got = withStub(t, stub{err: carried(context.Canceled, written)}).runContext(ctx, "meta", "set", "acme:doc", "status", "x")
	has(t, got, "INTERRUPTED", "rerun the command")
}

// hold commits the lock of an id in a store, as another machine would.
func (l *library) hold(store, id, message string) {
	l.t.Helper()
	git := gitIn(l.machine, l.dirs[store])
	git("", "update-ref", "refs/locks/"+id, git("", "commit-tree", "HEAD^{tree}", "-m", message))
}

const (
	checkoutLock = `{"v":1,"kind":"checkout","holder":"Bob","host":"laptop","pid":42,"started":"2026-12-20T08:00:00Z"}`
	commandLock  = `{"v":1,"kind":"command","holder":"Cat","host":"desk","pid":7,"started":"2026-12-19T08:00:00Z","limit":"1m"}`
)

func TestLockedWrites(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", "# Doc\n")
	l.add("acme:other", "# Other\n")
	l.hold("acme", id, checkoutLock)
	for _, args := range []string{"meta set acme:doc status draft", "order acme:doc --last", "move acme:doc acme:new", "delete acme:doc --force", "checkout acme:doc"} {
		has(t, l.refuses("LOCKED", 5, strings.Fields(args)...), "Holder:  Bob", "Host:    laptop", "eport the holder to the user, and do not wait or retry; only the user decides whether to run kb lock release acme:doc --force\n")
	}
	// A command lock past its limit is taken over.
	l.hold("acme", id, commandLock)
	l.commitsOnce("acme:doc", "meta", "set", "acme:doc", "status", "draft")
	l.want("", "", "lock", "list")
}

func TestLockCommands(t *testing.T) {
	t.Parallel()
	const gone, odd = "zzzzzzzzz2", "yyyyyyyyy2"
	l := newLibrary(t, "acme", "beta")
	id, free := l.add("acme:doc", "# Doc\n"), l.add("acme:free", "# Free\n")
	commitFile(l.machine, l.dirs["acme"], "loose.md", "# Loose\n")
	l.hold("beta", gone, commandLock)
	l.hold("acme", id, checkoutLock)
	l.hold("acme", odd, `{"v":9}`)

	const columns = "store,address,id,kind,holder,host,problem"
	acme := "acme\tacme:doc\t" + id + "\tcheckout\tBob\tlaptop\t\n"
	unread := "acme\t\t" + odd + "\t\t\t\tthe lock message is version 9, not 1\n"
	l.want("beta\t\t"+gone+"\tcommand\tCat\tdesk\t\n"+acme+unread, "", "lock", "list", "--fields", columns)
	l.want(acme+unread, "", "lock", "list", "acme", "--fields", columns)
	if got := strings.Split(strings.SplitAfter(l.run("lock", "list", "acme").stdout, "\n")[0], "\t"); len(got) != len(lockFields) || got[7] == "" || !strings.HasPrefix(got[6], "2026-12-") {
		t.Errorf("row = %q", got)
	}
	l.fails("INVALID_FIELDS", 2, "lock", "list", "--fields", "token")
	l.fails("NOT_FOUND", 3, "lock", "list", "nosuch")
	l.fails("INVALID_ARGUMENT", 2, "lock", "list", "")

	got := l.run("lock", "get", "acme:do")
	for _, want := range []string{"store\tacme\naddress\tacme:doc\nid\t" + id + "\nkind\tcheckout\nholder\tBob\nhost\tlaptop\npid\t42\nstarted\t2026-12-", "\nlimit\t\ntoken\t", "\nproblem\t\n"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("lock get = %+v, want %q in it", got, want)
		}
	}
	if got.stderr != "resolved: acme:doc\n" || got.exit != 0 {
		t.Errorf("lock get = %+v", got)
	}
	if got := l.run("lock", "get", gone); !strings.Contains(got.stdout, "store\tbeta\naddress\t\nid\t"+gone+"\nkind\tcommand\n") || !strings.Contains(got.stdout, "\nlimit\t1m\n") {
		t.Errorf("lock get = %+v", got)
	}
	empty := "kind\t\nholder\t\nhost\t\npid\t\nstarted\t\nage\t\nlimit\t\ntoken\t\nproblem\t\n"
	l.want("store\tacme\naddress\tacme:free\nid\t"+free+"\n"+empty, "unlocked: acme:free is not locked\n", "lock", "get", "acme:free")
	l.want("store\tacme\naddress\tacme:loose\nid\t\n"+empty, "unlocked: acme:loose is not locked\n", "lock", "get", "acme:loose")

	for _, args := range [][]string{{}, {"--force=false"}} {
		has(t, l.fails("INPUT_REQUIRED", 2, append([]string{"lock", "release", "acme:doc"}, args...)...), "report the holder to the user; only the user decides")
	}
	l.fails("NOT_FOUND", 3, "lock", "release", "acme:do", "--force")
	l.run("config", "set", "stores.acme.readonly", "true")
	l.fails("READONLY", 4, "lock", "release", "acme:doc", "--force")
	l.run("config", "unset", "stores.acme.readonly")
	l.setPolicy("readonly")

	released := func(name string, parts ...string) {
		t.Helper()
		got := l.run("lock", "release", name, "--force")
		if got.stdout != name+"\n" || got.exit != 0 {
			t.Errorf("lock release %s = %+v", name, got)
		}
		has(t, got, parts...)
	}
	released("acme:doc", "released: the checkout lock of Bob on host laptop, pid 42, started 2026-12-")
	released("acme:doc", "unlocked: acme:doc was not locked, so nothing was released\n")
	released(gone, "released: the command lock of Cat on host desk, pid 7")
	l.fails("NOT_FOUND", 3, "lock", "release", gone, "--force")
	released(odd, "released: a lock whose holder is unknown, started ", "the lock message is version 9, not 1\n")
	l.want("", "", "lock", "list")
}

func TestLockReleaseFencesTheHolder(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines)
	path := l.path("checkout", "acme:doc")
	attached := filepath.Join(filepath.Dir(path), must(docformat.AttachmentFilename(id, "a.txt"))(t))
	write(t, path, "mine")
	write(t, attached, "also mine")
	if got := l.run("lock", "release", "acme:doc", "--force"); got.exit != 0 {
		t.Fatalf("lock release = %+v", got)
	}
	l.refused(path, "FENCED", 5)
	if read(t, path) != "mine" || read(t, attached) != "also mine" {
		t.Error("the files of the fenced checkout changed")
	}
}

func TestLockListFailures(t *testing.T) {
	t.Parallel()
	a, b := hostedStore("a"), hostedStore("b")
	lock := docstore.Lock{Store: a, Info: gitlock.Info{ID: "abc", Kind: gitlock.KindCheckout, Holder: "Bob"}}
	offline := map[string]error{"b": errOffline}
	s := stub{
		listed:   []docstore.StoreStatus{{Store: a}, {Store: b}},
		locks:    map[string]docstore.LockList{"a": {Locks: []docstore.Lock{lock}}},
		lockErrs: offline,
	}
	got := withStub(t, s).run("lock", "list", "--fields", "store,id,holder")
	if got.stdout != "a\tabc\tBob\n" || got.exit != 75 {
		t.Errorf("lock list = %+v", got)
	}
	has(t, got, "lock_list_failed: b: UPSTREAM_ERROR: no answer from the host; fix: check the network\n", "1 of 2 stores' locks not listed: b (UPSTREAM_ERROR)", "run kb lock list again")

	stale := docstore.LockList{Notices: []docstore.Notice{{Store: a, Cause: errOffline}}}
	s.locks["a"], s.lockErrs = stale, map[string]error{"a": carried(fault.CodeAuthExpired.New("the token expired", "renew it"), stale), "b": errOffline}
	got = withStub(t, s).failsNoted("PARTIAL_FAILURE", 1, "lock", "list")
	has(t, got, "stale_clone: store a", "lock_list_failed: a: AUTH_EXPIRED: ", "lock_list_failed: b: ")
	got = withStub(t, s).failsNoted("AUTH_EXPIRED", 4, "lock", "list", "a")
	has(t, got, "stale_clone: store a")
	hasNot(t, got, "Result:", "lock_list_failed:")
}

func TestLockChangedHands(t *testing.T) {
	t.Parallel()
	state := docstore.LockState{Store: hostedStore("acme"), ID: "abc"}
	err := gitlock.CodeLocked.New("acme:doc is locked by another checkout", "report the holder").WithDetails([2]string{"holder", "Cat"})
	got := withStub(t, stub{err: carried(err, docstore.ReleasedLock{LockState: state})}).fails("LOCKED", 5, "lock", "release", "acme:doc", "--force")
	has(t, got, "Holder: Cat")
	hasNot(t, got, "released:", "unlocked:", "Result:")
	withStub(t, stub{err: carried(errOffline, state)}).fails("UPSTREAM_ERROR", 75, "lock", "get", "acme:doc")
}

// A release that failed may have landed, so nothing says to run it again.
func TestFailedLockRelease(t *testing.T) {
	t.Parallel()
	const check = "Fix:         run kb lock get acme:doc; if it is still locked, report the holder to the user; only the user decides whether to run kb lock release acme:doc --force\n"
	release := []string{"lock", "release", "acme:doc", "--force"}
	unknown := fault.CodeUpstreamError.New("whether the lock was released cannot be told", "run the command again").WithCause(context.Canceled).WithRetryAfter("30s")
	failed := stub{err: carried(unknown, docstore.ReleasedLock{LockState: docstore.LockState{Store: hostedStore("acme"), ID: "abc"}})}
	got := withStub(t, failed).fails("UPSTREAM_ERROR", 75, release...)
	has(t, got, "cannot be told", "Retry after: 30s", check)
	hasNot(t, got, "run the command again", "Result:")

	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&interrupt.Error{Signal: syscall.SIGTERM})
	for _, s := range []stub{failed, {err: context.Canceled}} {
		got = withStub(t, s).runContext(ctx, release...)
		has(t, got, "INTERRUPTED", strings.TrimPrefix(check, "Fix:         "))
		hasNot(t, got, "run the command again", "rerun the command")
	}

	refused := fault.CodeAuthExpired.New("the token expired", "renew it")
	has(t, withStub(t, stub{err: refused}).fails("AUTH_EXPIRED", 4, release...), "renew it")
}

// A command in a fix is safe to paste whatever the document is called.
func TestFixesQuoteTheDocument(t *testing.T) {
	t.Parallel()
	const document, quoted = "acme:Bad $(x);y/e", "'acme:Bad $(x);y/e'"
	m := newMachine(t)
	has(t, m.fails("INPUT_REQUIRED", 2, "delete", document), "run kb delete "+quoted+" --force")
	has(t, m.fails("INVALID_ARGUMENT", 2, "meta", "set", document, "a b", ""), "run kb meta unset "+quoted+" 'a b'")
	locks := []string{"run kb lock get " + quoted, "run kb lock release " + quoted + " --force"}
	has(t, m.fails("INPUT_REQUIRED", 2, "lock", "release", document), locks...)
	failed := stub{err: fault.CodeUpstreamError.New("no answer", "run the command again")}
	has(t, withStub(t, failed).fails("UPSTREAM_ERROR", 75, "lock", "release", document, "--force"), locks...)
}

func TestForceIsCheckedBeforeTheStoresOpen(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.open = func(docstore.Options) (stores, error) {
		t.Error("the stores were opened")
		return stub{}, nil
	}
	for _, args := range [][]string{{"delete", "acme:doc"}, {"lock", "release", "acme:doc"}} {
		m.fails("INPUT_REQUIRED", 2, args...)
		m.fails("INPUT_REQUIRED", 2, append(args, "--force=false")...)
	}
}
