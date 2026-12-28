package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"
	"github.com/p3bot/x/git/githost"
)

const author = "author: {name: \"Test\", email: \"test@example.com\"}\n"

// newAuthor is a machine that can commit, with settings saved as well.
func newAuthor(t *testing.T, settings string) *machine {
	t.Helper()
	m := newMachine(t)
	m.writeConfig(author + settings)
	return m
}

// initScratch creates the local store scratch and returns the repository its notice names.
func (m *machine) initScratch() string {
	m.t.Helper()
	got := m.run("store", "init", "scratch", "--local")
	path, hinted := strings.CutSuffix(got.stderr, "\nFor its details, run kb store get scratch\n")
	path, ok := strings.CutPrefix(path, "created: store scratch at ")
	if !ok || !hinted || got.exit != 0 || got.stdout != "scratch\n" || !filepath.IsAbs(path) {
		m.t.Fatalf("store init scratch --local = %+v", got)
	}
	if _, err := os.Stat(path); err != nil {
		m.t.Fatal(err)
	}
	return path
}

func has(t *testing.T, got result, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(got.stderr, part) {
			t.Errorf("stderr %q does not contain %q", got.stderr, part)
		}
	}
}

func hasNot(t *testing.T, got result, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(got.stderr, part) {
			t.Errorf("stderr %q contains %q", got.stderr, part)
		}
	}
}

func TestLocalStoreLifecycle(t *testing.T) {
	t.Parallel()
	m := newAuthor(t, "")
	m.want("", "", "store", "list")
	path := m.initScratch()

	got := m.run("store", "config", "get", "scratch")
	cfg, err := docformat.DecodeConfig([]byte(got.stdout))
	if err != nil || got.stderr != "" {
		t.Fatalf("config get = %+v: %v", got, err)
	}
	if want := fmt.Sprint(starterSchema()); fmt.Sprint(cfg.Schema) != want || strings.Contains(got.stdout, "policy") {
		t.Errorf("config.cue = %s, want the fields %s and no policy", got.stdout, want)
	}

	m.want("scratch\tlocal\t\t\t\n", "", "store", "list")
	m.want("local\tscratch\n", "", "store", "list", "--fields", "backend,name")
	m.fails("INVALID_FIELDS", 2, "store", "list", "--fields", "colour")
	m.want("name\tscratch\nalias\t\nbackend\tlocal\nrepo\t\ndriver\t\ndefault policy\texclusive\noverrides\t\n"+
		"read-only on this machine\tfalse\nsync TTL\t5m\nlast sync\t\n", "", "store", "get", "scratch")

	hasNot(t, m.fails("CONFLICT", 5, "store", "init", "scratch", "--local"), "alias")
	has(t, m.fails("INPUT_REQUIRED", 2, "store", "forget", "scratch"), "only copy", "deletes", "--force")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	got = m.run("store", "forget", "scratch", "--force")
	has(t, got, "removed: store scratch from this machine\nremoved: the only copy of its documents, at "+path+"\n")
	if got.stdout != "scratch\n" || got.exit != 0 {
		t.Errorf("forget = %+v", got)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the repository is still there: %v", err)
	}
	m.want("", "", "store", "list")
}

func TestStoreUsage(t *testing.T) {
	t.Parallel()
	m := newAuthor(t, "")
	for _, args := range [][]string{
		{"init", "a", "--local", "--alias", "b"}, {"init", "a", "github.com/o/r", "--local"}, {"init", "a", "github.com/o/r", "b"},
		{"init", "", "github.com/o/r"}, {"init", "", "--local"}, {"init", "github.com/o/r", "a"},
		{"register", "gitlab.com/o/r"}, {"init", "a", "gitlab.com/o/r"}, {"alias", "a", "b", "--clear"},
		{"rename", "a", "b"}, {"tag"}, {"remote"},
	} {
		m.fails("INVALID_ARGUMENT", 2, append([]string{"store"}, args...)...)
	}
	has(t, m.fails("INVALID_ARGUMENT", 2, "store", "register", "https://gitlab.com/o/r.git"), "not supported yet")
	for _, args := range [][]string{{"init"}, {"init", "--local"}, {"init", "a"}, {"init", "github.com/o/r"}, {"register"}, {"alias", "a"}, {"alias", "--clear"}, {"get"}, {"forget"}, {"config", "get"}, {"config", "checkout"}} {
		m.fails("INPUT_REQUIRED", 2, append([]string{"store"}, args...)...)
	}
	for _, args := range [][]string{{"get", "a"}, {"forget", "a"}, {"alias", "a", "b"}, {"config", "get", "a"}, {"config", "checkout", "a"}} {
		has(t, m.fails("NOT_FOUND", 3, append([]string{"store"}, args...)...), "kb store list")
	}
	m.fails("INVALID_ARGUMENT", 2, "reindex", "a")
	m.want("", "", "store", "list")
}

func TestEmptyFlags(t *testing.T) {
	t.Parallel()
	m := withStub(t, stub{asked: func(v any) { t.Errorf("docstore was asked for %+v", v) }})
	for _, test := range []struct {
		flag string
		args []string
	}{
		{"--alias", []string{"init", "a", "--local", "--alias="}},
		{"--alias", []string{"init", "acme", "github.com/acme/kb", "--alias", ""}},
		{"--alias", []string{"register", "github.com/acme/kb", "--alias", ""}},
		{"--fields", []string{"list", "--fields", ""}},
	} {
		has(t, m.fails("INVALID_ARGUMENT", 2, append([]string{"store"}, test.args...)...), "empty value for "+test.flag)
	}
}

func TestForgetCheckedOut(t *testing.T) {
	t.Parallel()
	m := newAuthor(t, "")
	m.store("")
	if _, err := m.docstore().CreateWithBody(context.Background(), "acme:doc", []byte("# Doc\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.docstore().Checkout(context.Background(), docstore.Input{Text: "acme:doc"}); err != nil {
		t.Fatal(err)
	}
	m.fails("CHECKED_OUT", 5, "store", "forget", "acme", "--force")
}

func TestAlias(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	m.want("acme\n", "", "store", "alias", "acme", "pb")
	m.want("acme\n", "", "store", "alias", "acme", "pb")
	m.want("acme\n", "alias: pb was replaced by main\n", "store", "alias", "pb", "main")
	m.want("acme\n", "alias: main was cleared\n", "store", "alias", "--clear", "acme")
	m.store("work")
	m.fails("CONFLICT", 5, "store", "alias", "work", "--clear")
	got := m.run("store", "alias", "work", "job")
	if got.stdout != "job\n" {
		t.Errorf("stdout = %q", got.stdout)
	}
	has(t, got, "alias: work was replaced by job\n", "aliased: job ")
}

const kept = "is still saved\n"

func TestForgetKeepsSettings(t *testing.T) {
	t.Parallel()
	m := newAuthor(t, "stores: scratch: \"sync-ttl\": \"1h\"\n")
	m.initScratch()
	has(t, m.run("store", "forget", "scratch", "--force"), "settings: stores.scratch.sync-ttl "+kept)
	m.initScratch()
	if got := m.run("store", "get", "scratch"); !strings.Contains(got.stdout, "sync TTL\t1h\n") {
		t.Errorf("store get = %+v, want the saved sync-ttl", got)
	}
}

func TestForgetSettingsOfSharedName(t *testing.T) {
	t.Parallel()
	const saved = "stores: acme: readonly: true\n"
	m := newMachine(t)
	m.store("")
	m.store("work")
	m.writeConfig(saved)
	forgotten := m.run("store", "forget", "work", "--force")
	has(t, forgotten, "removed: store work (named acme) from this machine\n")
	hasNot(t, forgotten, "settings:", "aliased:")

	m.store("work")
	got := m.run("store", "forget", "acme", "--force")
	has(t, got, "settings: stores.acme.readonly now applies to store acme (alias work)\n")
	if m.config() != saved {
		t.Errorf("config = %q, want it unchanged", m.config())
	}
}

func TestForgetListsOverriddenSettings(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("pb")
	m.writeConfig("stores: acme: readonly: true\nstores: pb: readonly: true\n")
	has(t, m.run("store", "forget", "pb", "--force"), "settings: stores.pb.readonly "+kept, "settings: stores.acme.readonly "+kept)
}

func TestAliasSettings(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	m.store("work")
	m.writeConfig("stores: acme: {readonly: true, author: email: \"a@example.com\"}\nstores: work: author: email: \"w@example.com\"\n")
	got := m.run("store", "alias", "acme", "main")
	has(t, got, "settings: stores.acme.readonly now applies to stores ", "main", "work")
	hasNot(t, got, "author.email")
	if strings.Count(got.stderr, "settings:") != 1 {
		t.Errorf("stderr %q does not hold one settings notice", got.stderr)
	}

	// A key under the alias given up is listed, as is one the new alias brings in.
	m.writeConfig("stores: main: \"sync-ttl\": \"1h\"\nstores: next: \"sync-ttl\": \"2h\"\n")
	has(t, m.run("store", "alias", "main", "next"), "stores.main.sync-ttl "+kept, "settings: stores.next.sync-ttl now applies to store next\n")
}

// gitIn returns a function that runs git in dir and returns what it prints.
func gitIn(m *machine, dir string) func(stdin string, args ...string) string {
	m.t.Helper()
	// gitcli drops the GIT_ variables, such as GIT_DIR, that would send these
	// writes to another repository.
	runner, err := gitcli.New(gitcli.Options{Env: m.system(nil, nil).host.GitEnv()})
	if err != nil {
		m.t.Fatal(err)
	}
	signature := &gitcli.Signature{Name: "T", Email: "t@example.com"}
	index := filepath.Join(m.t.TempDir(), "index")
	return func(stdin string, args ...string) string {
		m.t.Helper()
		out, err := runner.Run(context.Background(), gitcli.Command{
			Dir: dir, Args: args, Stdin: strings.NewReader(stdin), Author: signature, Committer: signature, IndexFile: index,
		})
		if err != nil {
			m.t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
}

// commitFile writes one file under .docstore/ in the repository in dir.
func commitFile(m *machine, dir, name, text string) {
	m.t.Helper()
	git := gitIn(m, dir)
	git("", "read-tree", "HEAD")
	git("", "update-index", "--add", "--cacheinfo", "100644,"+git(text, "hash-object", "-w", "--stdin")+",.docstore/"+name)
	git("", "update-ref", "HEAD", git("", "commit-tree", git("", "write-tree"), "-p", "HEAD", "-m", "test"))
}

// removeFile removes one file under .docstore/ in the repository in dir.
func removeFile(m *machine, dir, name string) {
	m.t.Helper()
	git := gitIn(m, dir)
	git("", "read-tree", "HEAD")
	git("0 "+strings.Repeat("0", 40)+"\t.docstore/"+name+"\n", "update-index", "--index-info")
	git("", "update-ref", "HEAD", git("", "commit-tree", git("", "write-tree"), "-p", "HEAD", "-m", "test"))
}

// commitConfig replaces the config.cue at the head of the repository in dir, or
// removes it when text is empty.
func commitConfig(m *machine, dir, text string) {
	m.t.Helper()
	git := gitIn(m, dir)
	name := "config.cue"
	if text == "" {
		name = "other.txt"
	}
	tree := git("100644 blob "+git(text, "hash-object", "-w", "--stdin")+"\t"+name+"\n", "mktree")
	root := git("040000 tree "+tree+"\t.docstore\n", "mktree")
	git("", "update-ref", "HEAD", git("", "commit-tree", root, "-m", "test"))
}

func TestStoreConfigUnusable(t *testing.T) {
	t.Parallel()
	m := newAuthor(t, "")
	path := m.initScratch()

	commitConfig(m, path, "name: 1\n")
	m.want("name: 1\n", "", "store", "config", "get", "scratch")
	got := m.run("store", "get", "scratch")
	has(t, got, "incomplete: ", "STORE_CONFIG_INVALID")
	if got.exit != 0 || !strings.Contains(got.stdout, "default policy\t\noverrides\t\n") {
		t.Errorf("store get = %+v, want no policy and exit 0", got)
	}

	commitConfig(m, path, "")
	m.fails("STORE_CONFIG_MISSING", 78, "store", "config", "get", "scratch")
	if got := m.run("store", "get", "scratch"); got.exit != 0 || !strings.Contains(got.stderr, "STORE_CONFIG_MISSING") {
		t.Errorf("store get = %+v", got)
	}

	commitConfig(m, path, "name: \"scratch\"\npolicy: {default: \"optimistic\", paths: {b: \"readonly\", \"a/c\": \"exclusive\"}}\nfields: {}\n")
	if got := m.run("store", "get", "scratch"); !strings.Contains(got.stdout, "default policy\toptimistic\noverrides\ta/c=exclusive,b=readonly\n") {
		t.Errorf("store get = %+v", got)
	}
}

// stub is docstore with some operations replaced.
type stub struct {
	stores
	created    docstore.CreatedStore
	registered docstore.RegisteredStore
	forgotten  docstore.ForgottenStore
	listed     []docstore.StoreStatus
	details    docstore.StoreDetails
	synced     []docstore.SyncOutcome
	reindexed  []docstore.ReindexOutcome
	checkedOut docstore.Checkout
	checkouts  []docstore.CheckoutStatus
	checkedIn  docstore.CheckedIn
	discarded  docstore.Discarded
	diff       docstore.Diff
	moved      docstore.Moved
	deleted    docstore.Deleted
	written    docstore.Written
	locks      map[string]docstore.LockList
	lockErrs   map[string]error
	lock       docstore.LockState
	released   docstore.ReleasedLock
	health     docstore.Health
	err        error
	// asked, when set, receives what an operation was called with.
	asked func(any)
}

// registration is the arguments of Register.
type registration struct{ address, alias string }

func (s stub) ask(v any) {
	if s.asked != nil {
		s.asked(v)
	}
}

func (s stub) InitHosted(_ context.Context, n docstore.NewHostedStore) (docstore.CreatedStore, error) {
	s.ask(n)
	return s.created, s.err
}
func (s stub) Register(_ context.Context, address, alias string) (docstore.RegisteredStore, error) {
	s.ask(registration{address, alias})
	return s.registered, s.err
}
func (s stub) Forget(context.Context, string) (docstore.ForgottenStore, error) {
	return s.forgotten, s.err
}
func (s stub) Get(_ context.Context, in docstore.Input) (docstore.Content, error) {
	s.ask(in)
	return docstore.Content{}, s.err
}
func (s stub) List(_ context.Context, req docstore.ListRequest) (docstore.Page[docstore.Entry], error) {
	s.ask(req)
	return docstore.Page[docstore.Entry]{}, s.err
}
func (s stub) Search(_ context.Context, req docstore.SearchRequest) (docstore.Page[docstore.Document], error) {
	s.ask(req)
	return docstore.Page[docstore.Document]{}, s.err
}
func (s stub) ListStores(context.Context) ([]docstore.StoreStatus, error) { return s.listed, nil }
func (s stub) Details(context.Context, string) (docstore.StoreDetails, error) {
	return s.details, s.err
}
func (s stub) Sync(context.Context, ...string) ([]docstore.SyncOutcome, error) {
	return s.synced, s.err
}
func (s stub) Reindex(context.Context, ...string) ([]docstore.ReindexOutcome, error) {
	return s.reindexed, s.err
}

func (s stub) Create(context.Context, string, ...docstore.FieldValue) (docstore.Checkout, error) {
	return s.checkedOut, s.err
}
func (s stub) Checkout(context.Context, docstore.Input) (docstore.Checkout, error) {
	return s.checkedOut, s.err
}
func (s stub) ListCheckouts(context.Context) ([]docstore.CheckoutStatus, error) {
	return s.checkouts, s.err
}
func (s stub) CreateWithBody(context.Context, string, []byte, ...docstore.FieldValue) (docstore.CheckedIn, error) {
	return s.checkedIn, s.err
}
func (s stub) Checkin(context.Context, string) (docstore.CheckedIn, error) {
	return s.checkedIn, s.err
}
func (s stub) Discard(context.Context, string) (docstore.Discarded, error) {
	return s.discarded, s.err
}
func (s stub) Diff(context.Context, string) (docstore.Diff, error) { return s.diff, s.err }
func (s stub) Move(_ context.Context, in docstore.Input, _ string, _ *docstore.Place) (docstore.Moved, error) {
	s.ask(in)
	return s.moved, s.err
}
func (s stub) Delete(_ context.Context, in docstore.Input) (docstore.Deleted, error) {
	s.ask(in)
	return s.deleted, s.err
}
func (s stub) MetaSet(_ context.Context, in docstore.Input, _, _ string) (docstore.Written, error) {
	s.ask(in)
	return s.written, s.err
}
func (s stub) MetaUnset(_ context.Context, in docstore.Input, _ string) (docstore.Written, error) {
	s.ask(in)
	return s.written, s.err
}
func (s stub) MetaAdd(_ context.Context, in docstore.Input, _ string, _ ...string) (docstore.Written, error) {
	s.ask(in)
	return s.written, s.err
}
func (s stub) MetaRemove(_ context.Context, in docstore.Input, _ string, _ ...string) (docstore.Written, error) {
	s.ask(in)
	return s.written, s.err
}
func (s stub) Order(_ context.Context, in docstore.Input, p docstore.Place) (docstore.Written, error) {
	s.ask([]docstore.Input{in, p.Target})
	return s.written, s.err
}
func (s stub) ListLocks(_ context.Context, store string) (docstore.LockList, error) {
	return s.locks[store], s.lockErrs[store]
}
func (s stub) GetLock(_ context.Context, in docstore.Input) (docstore.LockState, error) {
	s.ask(in)
	return s.lock, s.err
}
func (s stub) ForceRelease(_ context.Context, in docstore.Input) (docstore.ReleasedLock, error) {
	s.ask(in)
	return s.released, s.err
}

func (s stub) Doctor(context.Context) (docstore.Health, error) { return s.health, s.err }

func withStub(t *testing.T, s stub) *machine {
	t.Helper()
	m := newMachine(t)
	m.open = func(docstore.Options) (stores, error) { return s, nil }
	return m
}

func hostedStore(name string) docstore.Store {
	return docstore.Store{
		Key: name + "-key", Name: name, AddressName: name, Backend: docstore.BackendGitHub,
		Repo: docstore.Repo{Host: "github.com", Owner: name, Name: "kb", ID: "1"},
	}
}

func TestHostedArguments(t *testing.T) {
	t.Parallel()
	var asked any
	st := hostedStore("acme")
	m := withStub(t, stub{
		created: docstore.CreatedStore{Store: st}, registered: docstore.RegisteredStore{Store: st},
		asked: func(v any) { asked = v },
	})
	const repo = "github.com/acme/kb"
	for _, test := range []struct {
		args []string
		want any
	}{
		{[]string{"init", "docs", repo}, docstore.NewHostedStore{Repo: repo, Name: "docs", Schema: starterSchema()}},
		{[]string{"init", "docs", repo, "--alias", "pb"}, docstore.NewHostedStore{Repo: repo, Name: "docs", Alias: "pb", Schema: starterSchema()}},
		{[]string{"register", repo}, registration{address: repo}},
		{[]string{"register", repo, "--alias", "pb"}, registration{address: repo, alias: "pb"}},
	} {
		asked = nil
		if got := m.run(append([]string{"store"}, test.args...)...); got.exit != 0 || !reflect.DeepEqual(asked, test.want) {
			t.Errorf("store %v = %+v, and asked docstore for %+v, want %+v", test.args, got, asked, test.want)
		}
	}
}

// listsOnce is docstore whose registry cannot be read a second time.
type listsOnce struct {
	stores
	listed bool
}

func (l *listsOnce) ListStores(ctx context.Context) ([]docstore.StoreStatus, error) {
	if l.listed {
		return nil, errors.New("disk failed")
	}
	l.listed = true
	return l.stores.ListStores(ctx)
}

// A change that took effect is reported, with the error, when the settings it
// affects cannot be found.
func TestAffectedSettingsUnknown(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	m.open = func(opts docstore.Options) (stores, error) {
		opened, err := openDocstore(opts)
		return &listsOnce{stores: opened}, err
	}
	for _, args := range [][]string{{"alias", "acme", "pb"}, {"forget", "acme", "--force"}} {
		got := m.run(append([]string{"store"}, args...)...)
		if got.stdout != "acme\n" || got.exit != 1 {
			t.Errorf("store %v = %+v, want its output and exit 1", args, got)
		}
		has(t, got, "Error: the change is made, but the saved settings it affects are not known: disk failed")
	}
	m.open = nil
	m.want("", "", "store", "list")
}

func TestHostedInit(t *testing.T) {
	t.Parallel()
	made := docstore.CreatedStore{Store: hostedStore("acme"), Path: "/data/acme", Commit: "0123abcd", Visibility: githost.VisibilityPrivate}
	const created = "created: store acme in github.com/acme/kb commit 0123abcd\n"
	const details = "For its details, run kb store get acme\n"
	withStub(t, stub{created: made}).want("acme\n", created+details, "store", "init", "acme", "github.com/acme/kb")

	made.Visibility = githost.VisibilityPublic
	const public = "public: anyone can see the author name and email on saves and locks, and the host and document on locks\n"
	const hint = "To take no locks, see kb store init --help\n"
	withStub(t, stub{created: made}).want("acme\n", created+public+hint+details, "store", "init", "acme", "github.com/acme/kb")
	if help := newMachine(t).run("store", "init", "--help"); !strings.Contains(help.stdout, `policy: default: "optimistic"`) {
		t.Errorf("the help that the hint names does not say how to take no locks: %+v", help)
	}

	// An init that failed after it took effect still says what it made.
	err := fault.WithResult(errors.New("disk full"), made)
	got := withStub(t, stub{created: made, err: err}).run("store", "init", "acme", "github.com/acme/kb")
	has(t, got, created+public+hint, "Error: disk full")
	hasNot(t, got, "Result:", details)
	if got.stdout != "acme\n" || got.exit != 1 {
		t.Errorf("got %+v", got)
	}
	// One that failed before does not.
	if got := withStub(t, stub{err: errors.New("offline")}).run("store", "init", "acme", "github.com/acme/kb"); got.stdout != "" || strings.Contains(got.stderr, "created:") {
		t.Errorf("got %+v", got)
	}
}

// The clash is refused before the host is asked, so this runs the real docstore.
func TestHostedInitNameTaken(t *testing.T) {
	t.Parallel()
	m := newAuthor(t, "")
	m.store("")
	got := m.fails("CONFLICT", 5, "store", "init", "acme", "github.com/acme/kb")
	has(t, got, "run kb store init acme github.com/acme/kb --alias <alias>\n")
}

func TestRegister(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	withStub(t, stub{registered: docstore.RegisteredStore{Store: st}}).want("acme\n", "", "store", "register", "github.com/acme/kb")

	st.Alias = "pb"
	was := docstore.Repo{Host: "github.com", Owner: "old", Name: "kb", ID: "1"}
	m := withStub(t, stub{registered: docstore.RegisteredStore{Store: st, Existing: true, Notices: []docstore.Notice{{Store: st, MovedFrom: was}}}})
	m.want("acme\n", "existing: store acme, alias pb\n"+
		"moved: store acme moved from github.com/old/kb to github.com/acme/kb; its document addresses are unchanged\n"+
		"To change the alias, run kb store alias acme <alias>\n",
		"store", "register", "github.com/acme/kb", "--alias", "other")

	st.Alias = ""
	again := docstore.RegisteredStore{Store: st, Existing: true}
	withStub(t, stub{registered: again}).want("acme\n", "existing: store acme\nTo give it an alias, run kb store alias acme <alias>\n",
		"store", "register", "github.com/acme/kb")
	failed := withStub(t, stub{registered: again, err: fault.WithResult(errors.New("busy"), again)}).run("store", "register", "github.com/acme/kb")
	has(t, failed, "existing: store acme\n", "Error: busy")
	hasNot(t, failed, "To give it an alias")
}

func TestForgetHosted(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	s := stub{forgotten: docstore.ForgottenStore{Store: st, Path: "/data/acme"}, listed: []docstore.StoreStatus{{Store: st}}}
	const gone = "removed: store acme from this machine\n"
	withStub(t, s).want("acme\n", gone+"To add it again, run kb store register github.com/acme/kb\n", "store", "forget", "acme")

	aliased := s
	aliased.forgotten.Store.Alias = "pb"
	has(t, withStub(t, aliased).run("store", "forget", "acme"), "run kb store register github.com/acme/kb --alias pb\n")

	s.err = fault.WithResult(errors.New("busy"), s.forgotten)
	got := withStub(t, s).run("store", "forget", "acme")
	has(t, got, gone+"Files may remain at /data/acme\n", "Error: busy")
	hasNot(t, got, "To add it again", "Result:")
	if got.stdout != "acme\n" || got.exit != 1 {
		t.Errorf("got %+v", got)
	}

	local := docstore.Store{Key: "k", Name: "scratch", AddressName: "scratch", Backend: docstore.BackendLocal}
	f := docstore.ForgottenStore{Store: local, Path: "/data/scratch", OnlyCopy: true}
	got = withStub(t, stub{forgotten: f, err: fault.WithResult(errors.New("busy"), f)}).run("store", "forget", "scratch", "--force")
	has(t, got, "removed: store scratch from this machine\nFiles may remain at /data/scratch, and may be the only copy\n")
	hasNot(t, got, "the only copy of its documents")
}

func TestStoreGetReplaced(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	replaced := docstore.CodeRepoReplaced.New("another repository", "ask the user")
	d := docstore.StoreDetails{Notices: []docstore.Notice{{Store: st, Cause: replaced}}}
	d.Store, d.Config = st, &docstore.StoreConfig{DefaultPolicy: docformat.PolicyExclusive}
	got := withStub(t, stub{details: d}).run("store", "get", "acme")
	has(t, got, "replaced: ")
	hasNot(t, got, "stale_clone:", "incomplete:")

	got = withStub(t, stub{err: fault.WithResult(errors.New("broken"), d)}).run("store", "get", "acme")
	has(t, got, "replaced: ", "Error: broken")
	hasNot(t, got, "Result:")
	if got.stdout != "" || got.exit != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestSyncResolvesFirst(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	has(t, m.fails("NOT_FOUND", 3, "sync", "acme", "nosuch"), "nosuch")
	m.want("acme\tok\t\n", "", "sync", "acme", "acme")
	m.want("acme\tok\t\n", "", "sync")
	m.want("acme\n", "", "reindex")
}

func TestSyncFailures(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	outcome := func(name string, err error) docstore.SyncOutcome {
		return docstore.SyncOutcome{Store: hostedStore(name), LastSync: at, Err: err}
	}
	row := func(name, result string) string {
		return name + "\t" + result + "\t" + at.Local().Format("2006-01-02T15:04:05-07:00") + "\n"
	}
	expired := fault.CodeAuthExpired.New("the token expired", "renew the token")
	replaced := docstore.CodeRepoReplaced.New("another repository", "ask the user")
	offline := fault.CodeUpstreamError.New("no answer", "run it again")
	limited := fault.CodeRateLimited.New("too many", "wait")

	tests := map[string]struct {
		outcomes []docstore.SyncOutcome
		exit     int
		stdout   string
		stderr   []string
	}{
		"different codes": {
			[]docstore.SyncOutcome{outcome("a", expired), outcome("b", nil), outcome("c", replaced)}, 1,
			row("a", "failed") + row("b", "ok") + row("c", "failed"),
			[]string{
				"sync_failed: a: AUTH_EXPIRED: the token expired; fix: renew the token\n", "sync_failed: c: REPO_REPLACED: ", "replaced: another repository now holds the address of store c,",
				"Error: 2 of 3 stores not synced: a (AUTH_EXPIRED), c (REPO_REPLACED)", "PARTIAL_FAILURE", "follow the fix shown for each of: a, c",
			},
		},
		"all transient": {
			[]docstore.SyncOutcome{outcome("a", offline), outcome("b", limited), outcome("c", nil)}, 75,
			row("a", "failed") + row("b", "failed") + row("c", "ok"), []string{"UPSTREAM_ERROR", "Fix:  run kb sync a b\n"},
		},
		"one requested": {
			[]docstore.SyncOutcome{outcome("a", expired)}, 4, row("a", "failed"), []string{"Error: the token expired\n  Code: AUTH_EXPIRED"},
		},
		"no code": {
			[]docstore.SyncOutcome{outcome("a", errors.New("disk\nfull")), outcome("b", nil)}, 1, row("a", "failed") + row("b", "ok"),
			[]string{"sync_failed: a: UNKNOWN: disk full; fix: run the command again with --debug", "PARTIAL_FAILURE", "Fix:  for a: run the command again with --debug"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := withStub(t, stub{synced: test.outcomes}).run("sync")
			if got.stdout != test.stdout || got.exit != test.exit {
				t.Errorf("got %+v, want exit %d and stdout %q", got, test.exit, test.stdout)
			}
			has(t, got, test.stderr...)
		})
	}

	moved := outcome("a", nil)
	moved.MovedFrom = docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}
	has(t, withStub(t, stub{synced: []docstore.SyncOutcome{moved}}).run("sync"), "moved: store a moved from github.com/old/kb")

	// What stopped them all is the error, beside the stores already tried.
	tried := []docstore.SyncOutcome{outcome("a", expired)}
	got := withStub(t, stub{synced: tried, err: fault.WithResult(errors.New("stopped"), tried)}).run("sync")
	has(t, got, "sync_failed: a: ", "Error: stopped")
	hasNot(t, got, "Result:")
	if got.stdout != row("a", "failed") {
		t.Errorf("stdout = %q", got.stdout)
	}
}

func TestReindexFailures(t *testing.T) {
	t.Parallel()
	bad := docstore.CodeStoreUnreadable.New("git cannot read it", "ask the user")
	got := withStub(t, stub{reindexed: []docstore.ReindexOutcome{
		{Store: hostedStore("a"), Err: bad}, {Store: hostedStore("b")}, {Store: hostedStore("c"), Err: bad},
	}}).run("reindex")
	has(t, got, "reindex_failed: a: STORE_UNREADABLE: git cannot read it; fix: ask the user\n", "reindex_failed: c: ",
		"2 of 3 stores not reindexed", "PARTIAL_FAILURE", "for a, c: ask the user")
	if got.stdout != "b\n" || got.exit != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestAliasedNotice(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	st.Alias, st.AddressName = "work", "work"
	m := withStub(t, stub{
		created: docstore.CreatedStore{Store: st}, registered: docstore.RegisteredStore{Store: st},
		synced: []docstore.SyncOutcome{{Store: st}}, reindexed: []docstore.ReindexOutcome{{Store: st}},
	})
	for _, args := range [][]string{
		{"store", "init", "acme", "github.com/acme/kb", "--alias", "work"}, {"store", "register", "github.com/acme/kb", "--alias", "work"},
		{"sync"}, {"reindex"},
	} {
		has(t, m.run(args...), "aliased: work is this machine's alias for store acme (github.com/acme/kb)")
	}
}
