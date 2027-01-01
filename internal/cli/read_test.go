package cli

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
)

// library is a machine with local stores of documents.
type library struct {
	*machine
	docs *docstore.Stores
	// dirs is each store's repository, by name.
	dirs map[string]string
}

func newLibrary(t *testing.T, names ...string) *library {
	t.Helper()
	m := newAuthor(t)
	l := &library{machine: m, docs: m.docstore(), dirs: map[string]string{}}
	for _, name := range names {
		made, err := l.docs.InitLocal(context.Background(), docstore.NewLocalStore{Name: name, Schema: starterSchema()})
		if err != nil {
			t.Fatal(err)
		}
		l.dirs[name] = made.Path
	}
	return l
}

// show is the committed text of a file of a store.
func (l *library) show(store, name string) string {
	l.t.Helper()
	return gitIn(l.machine, l.dirs[store])("", "show", "HEAD:"+storeDir(l.machine, l.dirs[store])+name)
}

// ticketKind is the kind of another tool, whose stores kb only manages.
func ticketKind() docstore.Kind {
	return docstore.Kind{StoreKind: docformat.StoreKind{Name: "ticket", Extension: ".md", Syntax: docformat.SyntaxMarkdown}}
}

// other adds a store of another kind, and returns the stores as its tool has them.
func (l *library) other(name string, kind docstore.Kind) *docstore.Stores {
	l.t.Helper()
	tool := l.docstoreOf(kind, time.Now)
	l.dirs[name] = must(tool.InitLocal(context.Background(), docstore.NewLocalStore{Name: name, Schema: starterSchema()}))(l.t).Path
	return tool
}

func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// add commits a document and returns its id.
func (l *library) add(address, body string, meta ...docstore.FieldValue) string {
	l.t.Helper()
	return must(l.docs.CreateWithBody(context.Background(), address, []byte(body), meta...))(l.t).ID
}

func (l *library) checkout(address string) docstore.Checkout {
	l.t.Helper()
	return must(l.docs.Checkout(context.Background(), docstore.Input{Text: address}))(l.t)
}

func (l *library) set(document, field, value string) {
	l.t.Helper()
	must(l.docs.MetaSet(context.Background(), docstore.Input{Text: document}, field, value))(l.t)
}

func TestGet(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	const body = "# Go\r\n\ttabs \x1b[1m and no final newline"
	id := l.add("acme:designs/go-style", body)
	l.add("beta:notes/other", "# Other\n")

	for _, input := range []string{"acme:designs/go-style", id} {
		l.want(body, "", "get", input)
	}
	for _, input := range []string{"go-sty", "acme:go-style", "GO-STYLE"} {
		l.want(body, "resolved: acme:designs/go-style\n", "get", input)
	}
	has(t, l.fails("NOT_FOUND", 3, "get", "nosuch"), "kb search", "kb list")
	has(t, l.fails("INVALID_ARGUMENT", 2, "get", "./designs/go-style.md"), "kb checkin <path>", "kb discard <path>")
	has(t, l.fails("INVALID_ARGUMENT", 2, "get", "acme@v1:designs/go-style"), "pinned to a revision, which is not supported")
	l.fails("INPUT_REQUIRED", 2, "get")

	co := l.checkout("acme:designs/go-style")
	if err := os.WriteFile(co.Path, []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := l.run("get", id)
	if got.stdout != body || got.exit != 0 {
		t.Errorf("get = %+v, want the committed text", got)
	}
	has(t, got, "live_checkout: ", co.Path, " ago\n")

	draft := must(l.docs.Create(context.Background(), "acme:draft"))(t)
	has(t, l.fails("NOT_FOUND", 3, "get", draft.ID), "never checked in")
}

func TestGetAttachment(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	l.attach("acme:doc", "shape.svg", "<svg/>")
	got := l.run("get", "acme:do", "shape.svg")
	path := strings.TrimSuffix(got.stdout, "\n")
	if data, err := os.ReadFile(path); err != nil || string(data) != "<svg/>" || !filepath.IsAbs(path) {
		t.Errorf("get = %+v: file holds %q, %v", got, data, err)
	}
	if got.stderr != "resolved: acme:doc\n" {
		t.Errorf("stderr = %q", got.stderr)
	}
	has(t, l.fails("NOT_FOUND", 3, "get", "acme:doc", "nosuch.svg"), "Accepted: shape.svg")
	has(t, l.fails("INVALID_ARGUMENT", 2, "get", "acme:doc", ""), "the attachment name is empty")
}

// attach commits an attachment to a document.
func (l *library) attach(address, name, content string) {
	l.t.Helper()
	source := filepath.Join(l.t.TempDir(), name)
	if err := os.WriteFile(source, []byte(content), 0o600); err != nil {
		l.t.Fatal(err)
	}
	co := l.checkout(address)
	must(l.docs.Attach(context.Background(), co.Path, source, ""))(l.t)
	must(l.docs.Checkin(context.Background(), co.Path))(l.t)
}

func TestAmbiguousNamesAliases(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	must(l.docs.InitLocal(context.Background(), docstore.NewLocalStore{Name: "acme", Alias: "work"}))(t)
	l.add("acme:guide", "a")
	l.add("work:guide", "b")
	got := l.failsNoted("AMBIGUOUS", 2, "get", "guide")
	has(t, got, "Accepted: acme:guide, work:guide\n", "aliased: work is this machine's alias")
	l.want("b", "", "get", "work:guide")
	if got := l.run("meta", "get", "work:gui"); strings.Count(got.stderr, "aliased:") != 1 || got.exit != 0 {
		t.Errorf("meta get = %+v, want one aliased notice", got)
	}
}

// Being in a repository never settles which document an input names.
func TestAmbiguousInEveryDirectory(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.add("acme:guide", "a")
	l.add("beta:guide", "b")
	repo := t.TempDir()
	git := gitIn(l.machine, repo)
	git("", "init", "--quiet")
	git("", "config", "remote.origin.url", "https://github.com/beta/kb.git")
	for _, dir := range []string{l.home, repo} {
		l.cwd = dir
		for _, args := range [][]string{{"get", "guide"}, {"meta", "get", "guide"}} {
			has(t, l.fails("AMBIGUOUS", 2, args...), "acme:guide", "beta:guide")
		}
	}
}

func TestManyMatches(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	for _, c := range "abcdefghijk" {
		l.add("acme:note-"+string(c), "x")
	}
	got := l.fails("AMBIGUOUS", 2, "get", "note")
	has(t, got, "Matches: 11\n", "narrow the input")
	hasNot(t, got, "Accepted:")
}

// The remote reaches docstore only as the order of candidates.
func TestWorkingDirectoryRemote(t *testing.T) {
	t.Parallel()
	var asked docstore.Input
	m := withStub(t, stub{asked: func(v any) { asked = v.(docstore.Input) }})
	repo := t.TempDir()
	git := gitIn(m, repo)
	git("", "init", "--quiet")
	git("", "config", "remote.fork.url", "https://github.com/fork/kb.git")
	check := func(dir, input, want string) {
		t.Helper()
		m.cwd = dir
		if got := m.run("get", input); got.exit != 0 || asked != (docstore.Input{Text: input, Remote: want}) {
			t.Errorf("get %s in %s = %+v, and asked for %+v, want the remote %q", input, dir, got, asked, want)
		}
	}
	check(repo, "guide", "https://github.com/fork/kb.git")
	git("", "config", "remote.origin.url", "git@github.com:acme/kb.git")
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	check(sub, "guide", "git@github.com:acme/kb.git")
	check(repo, "acme:guide", "")
	check(m.home, "guide", "")
	check(filepath.Join(repo, "gone"), "guide", "")
}

// stale makes every read of a real store report that it was served stale.
type stale struct {
	stores
	notice docstore.Notice
	// failing is the stores that the notice is given for.
	failing []string
	// config limits the notice of a listing to the read of a config.cue.
	config bool
}

func (s stale) notices(ctx context.Context) []docstore.Notice {
	known, err := registered(ctx, s.stores)
	if err != nil {
		panic(err)
	}
	var out []docstore.Notice
	for _, name := range s.failing {
		n := s.notice
		n.Store = hostedStore(name)
		// The key is the real store's, as in a notice of docstore's own.
		n.Store.Key = known[slices.IndexFunc(known, func(st docstore.Store) bool { return st.Name == name })].Key
		out = append(out, n)
	}
	return out
}

func (s stale) Get(ctx context.Context, in docstore.Input) (docstore.Content, error) {
	v, err := s.stores.Get(ctx, in)
	v.Notices = s.notices(ctx)
	return v, carried(err, v)
}
func (s stale) GetAttachment(ctx context.Context, in docstore.Input, name string) (docstore.AttachmentCopy, error) {
	v, err := s.stores.GetAttachment(ctx, in, name)
	v.Notices = s.notices(ctx)
	return v, carried(err, v)
}
func (s stale) List(ctx context.Context, req docstore.ListRequest) (docstore.Page[docstore.Entry], error) {
	v, err := s.stores.List(ctx, req)
	if !s.config {
		v.Notices = s.notices(ctx)
	}
	return v, carried(err, v)
}
func (s stale) Search(ctx context.Context, req docstore.SearchRequest) (docstore.Page[docstore.Document], error) {
	v, err := s.stores.Search(ctx, req)
	v.Notices = s.notices(ctx)
	return v, carried(err, v)
}
func (s stale) MetaGet(ctx context.Context, in docstore.Input) (docstore.Metadata, error) {
	v, err := s.stores.MetaGet(ctx, in)
	v.Notices = s.notices(ctx)
	return v, carried(err, v)
}
func (s stale) ReadConfig(ctx context.Context, store string) (docstore.ConfigFile, error) {
	v, err := s.stores.ReadConfig(ctx, store)
	v.Notices = s.notices(ctx)
	return v, carried(err, v)
}

func carried(err error, v any) error {
	if err == nil {
		return nil
	}
	return fault.WithResult(err, v)
}

func (l *library) stale(s stale) {
	l.open = func(opts docstore.Options) (stores, error) {
		opened, err := openDocstore(opts)
		s.stores = opened
		return s, err
	}
}

var errOffline = fault.CodeUpstreamError.New("no answer from the host", "check the network")

func TestStaleReads(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.add("acme:guide", "# Guide\n")
	l.add("acme:other", "# Other\n")
	l.stale(stale{notice: docstore.Notice{Cause: errOffline}, failing: []string{"acme"}})
	const notice = "stale_clone: store acme was read from its clone, never synced: no answer from the host\n"
	reads := [][]string{
		{"get", "acme:guide"}, {"list", "acme:"}, {"list", "--fields", "status"}, {"search", "guide", "--store", "acme"},
		{"meta", "get", "acme:guide"}, {"meta", "get", "acme:guide", "status"},
	}
	for _, args := range reads {
		got := l.run(args...)
		if got.exit != 0 || got.stdout == "" || strings.Count(got.stderr, notice) != 1 {
			t.Errorf("kb %v = %+v, want a result and one stale_clone notice", args, got)
		}
		hasNot(t, got, "sync_failed:")

		got = l.failsNoted("UPSTREAM_ERROR", 75, append(args, "--refresh")...)
		has(t, got, "sync_failed: acme: UPSTREAM_ERROR: no answer from the host; fix: check the network\n", "narrow the command", "drop --refresh")
		hasNot(t, got, "stale_clone:", "Result:", "Showing")
		if strings.Count(got.stderr, "sync_failed:") != 1 {
			t.Errorf("kb %v --refresh: stderr %q repeats the failure", args, got.stderr)
		}
	}

	// A stale answer is not the one asked for, but a mistake in the command is.
	for _, args := range [][]string{{"get", "nosuch"}, {"get", "acme:e"}, {"list", "acme:", "--fields", "nosuch"}, {"meta", "get", "acme:guide", "nosuch"}} {
		plain := l.run(args...)
		if plain.exit != 2 && plain.exit != 3 {
			t.Errorf("kb %v = %+v, want its own error", args, plain)
		}
		has(t, plain, notice+"Error: ")
		hasNot(t, l.failsNoted("UPSTREAM_ERROR", 75, append(args, "--refresh")...), "NOT_FOUND", "AMBIGUOUS", "no field")
	}
	got := l.failsNoted("CURSOR_INVALID", 5, "list", "acme:", "--next", "x", "--refresh")
	has(t, got, "sync_failed: acme: ")
}

func TestRefreshCount(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta", "gamma")
	l.add("acme:guide", "# Guide\n")
	must(l.docs.SetAlias(context.Background(), "acme", "pb"))(t)
	l.stale(stale{notice: docstore.Notice{Cause: errOffline}, failing: []string{"acme"}})
	for _, test := range []struct {
		args []string
		// want is the start of the error: of a count, or of the one store's own.
		want string
	}{
		{[]string{"get", "acme:guide"}, "Error: no answer"},
		{[]string{"get", "guide"}, "Error: 1 of 3 stores not synced: acme (UPSTREAM_ERROR)"},
		{[]string{"list", "acme:"}, "Error: no answer"},
		{[]string{"list"}, "Error: 1 of 3 stores not synced"},
		{[]string{"search", "x", "--store", "acme", "--store", "pb"}, "Error: no answer"},
		{[]string{"search", "x", "--store", "acme", "--store", "beta"}, "Error: 1 of 2 stores not synced"},
		{[]string{"meta", "get", "acme:guide"}, "Error: 1 of 3 stores not synced"},
		{[]string{"meta", "get", "acme:nosuch"}, "Error: no answer"},
	} {
		has(t, l.failsNoted("UPSTREAM_ERROR", 75, append(test.args, "--refresh")...), test.want)
	}
	has(t, l.run("list", "--refresh"), "Fix:  run kb sync acme; or narrow the command")

	expired := fault.CodeAuthExpired.New("the token expired", "renew the token")
	l.stale(stale{notice: docstore.Notice{Cause: expired}, failing: []string{"acme", "beta"}})
	has(t, l.failsNoted("PARTIAL_FAILURE", 1, "list", "--refresh"), "2 of 3 stores not synced")
	l.stale(stale{notice: docstore.Notice{Cause: expired}, failing: []string{"acme"}})
	has(t, l.failsNoted("AUTH_EXPIRED", 4, "list", "acme:", "--fields", "address", "--refresh"), "the token expired")
}

// One field printed from a store that was named depends on no other store, though
// docstore reads the back-links from every one.
func TestFieldDependsOnItsStore(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	id := l.add("acme:guide", "# Guide\n", docstore.FieldValue{Field: "status", Value: "draft"})
	old := docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}
	lacks := &docstore.OwnWrite{Commit: "abc"}
	l.stale(stale{notice: docstore.Notice{Cause: errOffline, Lacks: lacks}, failing: []string{"beta"}})
	for _, refresh := range [][]string{nil, {"--refresh"}} {
		l.want("draft\n", "", append([]string{"meta", "get", "acme:guide", "status"}, refresh...)...)
		l.want("acme:guide\n", "", append([]string{"meta", "get", "acme:guide", "address"}, refresh...)...)
		has(t, l.fails("INVALID_ARGUMENT", 2, append([]string{"meta", "get", "acme:guide", "nosuch"}, refresh...)...), "no field")
	}
	for _, args := range [][]string{{"meta", "get", "acme:guide"}, {"meta", "get", id, "status"}} {
		has(t, l.run(args...), "stale_clone: store beta ", "missing_own_write: ")
		has(t, l.failsNoted("UPSTREAM_ERROR", 75, append(args, "--refresh")...), "1 of 2 stores not synced: beta")
	}

	l.stale(stale{notice: docstore.Notice{Cause: errOffline, Lacks: lacks, MovedFrom: old}, failing: []string{"beta"}})
	got := l.run("meta", "get", "acme:guide", "status", "--refresh")
	has(t, got, "moved: store beta ")
	hasNot(t, got, "stale_clone:", "sync_failed:", "missing_own_write:")
	if got.stdout != "draft\n" || got.exit != 0 {
		t.Errorf("got %+v, want the field and only the move of beta", got)
	}
}

func TestRefreshKeepsOtherNotices(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:guide", "# Guide\n")
	replaced := docstore.CodeRepoReplaced.New("another repository", "ask the user")
	old := docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}
	l.stale(stale{notice: docstore.Notice{Cause: replaced, MovedFrom: old, Lacks: &docstore.OwnWrite{Commit: "abc"}}, failing: []string{"acme"}})
	has(t, l.failsNoted("REPO_REPLACED", 78, "get", "guide", "--refresh"), "replaced: ", "moved: ", "missing_own_write: ", "sync_failed: acme: REPO_REPLACED: ")
}

// A failure that only the read of a schema met fails a refresh too.
func TestRefreshOfASchema(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:guide", "# Guide\n")
	l.stale(stale{notice: docstore.Notice{Cause: errOffline}, failing: []string{"acme"}, config: true})
	l.want("acme:guide\n", "", "list", "--fields", "address", "--refresh")
	l.failsNoted("UPSTREAM_ERROR", 75, "list", "--fields", "status", "--refresh")
}

func TestRefreshOverridesEveryTTL(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:guide", "# Guide\n")
	l.writeConfig(author + "\"sync-ttl\": \"1h\"\n")
	var got docstore.Options
	l.open = func(opts docstore.Options) (stores, error) {
		got = opts
		return openDocstore(opts)
	}
	for _, args := range [][]string{{"get", "guide"}, {"list"}, {"search", "guide"}, {"meta", "get", "guide"}} {
		if r := l.run(args...); r.exit != 0 || *got.Settings.SyncTTL != time.Hour || got.OverrideSyncTTL != nil {
			t.Errorf("kb %v = %+v, under %+v", args, r, got)
		}
		if r := l.run(append(args, "--refresh")...); r.exit != 0 || got.OverrideSyncTTL == nil || *got.OverrideSyncTTL != 0 {
			t.Errorf("kb %v --refresh = %+v, under %+v", args, r, got)
		}
	}
}

// synced tells the sync TTL that each docstore call of a command is made under.
type synced struct {
	stores
	called func(call string)
}

func (s synced) List(ctx context.Context, req docstore.ListRequest) (docstore.Page[docstore.Entry], error) {
	s.called("list")
	return s.stores.List(ctx, req)
}
func (s synced) MetaGet(ctx context.Context, in docstore.Input) (docstore.Metadata, error) {
	s.called("meta get")
	return s.stores.MetaGet(ctx, in)
}
func (s synced) ReadConfig(ctx context.Context, store string) (docstore.ConfigFile, error) {
	s.called("config " + store)
	return s.stores.ReadConfig(ctx, store)
}

// Only the first call of a command may sync a store.
func TestSchemaReadsDoNotSync(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	draft := must(l.docs.Create(context.Background(), "acme:draft"))(t).ID
	var calls []string
	l.open = func(opts docstore.Options) (stores, error) {
		opened, err := openDocstore(opts)
		ttl := "saved"
		if over := opts.OverrideSyncTTL; over != nil {
			ttl = map[time.Duration]string{0: "0", math.MaxInt64: "never"}[*over]
		}
		return synced{stores: opened, called: func(call string) { calls = append(calls, call+" "+ttl) }}, err
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"list", "--fields", "status"}, "list %, config acme never, config beta never"},
		{[]string{"list", "--fields", "title"}, "list %"},
		{[]string{"meta", "get", draft, "status"}, "meta get %, config acme never"},
	} {
		for first, flags := range map[string][]string{"saved": nil, "0": {"--refresh"}} {
			calls = nil
			got := l.run(append(test.args, flags...)...)
			if want := strings.ReplaceAll(test.want, "%", first); got.exit != 0 || strings.Join(calls, ", ") != want {
				t.Errorf("kb %v %v = %+v, with the calls %q, want %q", test.args, flags, got, calls, want)
			}
		}
	}
}

func TestNoticesOfTwoReads(t *testing.T) {
	t.Parallel()
	st, moved := hostedStore("acme"), hostedStore("acme")
	moved.Repo.Name = "new"
	r := &reading{}
	r.add([]docstore.Notice{{Store: st, Cause: errOffline}})
	r.add([]docstore.Notice{{Store: moved, MovedFrom: st.Repo, Cause: errors.New("second")}, {Store: hostedStore("beta")}})
	if len(r.found) != 2 || !errors.Is(r.found[0].Cause, errOffline) || r.found[0].Store.Repo.Name != "new" || r.found[0].MovedFrom != st.Repo {
		t.Errorf("found = %+v", r.found)
	}
}
