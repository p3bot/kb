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

// documentConfig is the keys of a config.cue that make a store one of documents.
const documentConfig = "format: \"docstore\"\nkind: {name: \"document\", extension: \".md\", syntax: \"markdown\"}\n"

const author = "author: {name: \"Test\", email: \"test@example.com\"}\n"

// newAuthor is a machine that can commit.
func newAuthor(t *testing.T) *machine {
	t.Helper()
	m := newMachine(t)
	m.writeConfig(author)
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
	m := newAuthor(t)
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

	m.want("scratch\tlocal\t\t\t\tdocument\tscratch\n", "", "store", "list")
	m.want("local\tscratch\n", "", "store", "list", "--fields", "backend,name")
	m.fails("INVALID_FIELDS", 2, "store", "list", "--fields", "colour")
	m.want("name\tscratch\nalias\t\nbackend\tlocal\nrepo\t\ndriver\t\ndefault policy\texclusive\noverrides\t\n"+
		"read-only on this machine\tfalse\nsync TTL\t5m\nlast sync\t\nkind\tdocument\ndirectory\tscratch\n", "", "store", "get", "scratch")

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
	m := newAuthor(t)
	for _, args := range [][]string{
		{"init", "a", "--local", "--alias", "b"}, {"init", "a", "github.com/o/r", "--local"}, {"init", "a", "github.com/o/r", "docs", "--local"}, {"init", "a", "github.com/o/r", "docs", "b"},
		{"init", "", "github.com/o/r"}, {"init", "", "--local"}, {"init", "github.com/o/r", "a", "docs"}, {"init", "a", "github.com/o/r", ""},
		{"register", "gitlab.com/o/r"}, {"init", "a", "gitlab.com/o/r", "docs"}, {"alias", "a", "b", "--clear"},
		{"rename", "a", "b"}, {"tag"}, {"remote"},
	} {
		m.fails("INVALID_ARGUMENT", 2, append([]string{"store"}, args...)...)
	}
	has(t, m.fails("INVALID_ARGUMENT", 2, "store", "register", "https://gitlab.com/o/r.git"), "not supported yet")
	for _, args := range [][]string{{"init"}, {"init", "--local"}, {"init", "a"}, {"init", "github.com/o/r"}, {"init", "a", "github.com/o/r"}, {"reclone"}, {"register"}, {"alias", "a"}, {"alias", "--clear"}, {"get"}, {"forget"}, {"config", "get"}, {"config", "checkout"}} {
		m.fails("INPUT_REQUIRED", 2, append([]string{"store"}, args...)...)
	}
	for _, args := range [][]string{{"get", "a"}, {"forget", "a"}, {"alias", "a", "b"}, {"reclone", "a"}, {"config", "get", "a"}, {"config", "checkout", "a"}} {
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
		{"--alias", []string{"init", "acme", "github.com/acme/kb", "docs", "--alias", ""}},
		{"--alias", []string{"register", "github.com/acme/kb", "--alias", ""}},
		{"--fields", []string{"list", "--fields", ""}},
	} {
		has(t, m.fails("INVALID_ARGUMENT", 2, append([]string{"store"}, test.args...)...), "empty value for "+test.flag)
	}
}

func TestForgetCheckedOut(t *testing.T) {
	t.Parallel()
	m := newAuthor(t)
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

// storeDir is the directory of the local store whose repository is in dir, which
// holds nothing else.
func storeDir(m *machine, dir string) string {
	m.t.Helper()
	return gitIn(m, dir)("", "ls-tree", "--name-only", "HEAD") + "/"
}

// commitFile writes one file in the store whose repository is in dir.
func commitFile(m *machine, dir, name, text string) {
	m.t.Helper()
	git := gitIn(m, dir)
	git("", "read-tree", "HEAD")
	git("", "update-index", "--add", "--cacheinfo", "100644,"+git(text, "hash-object", "-w", "--stdin")+","+storeDir(m, dir)+name)
	git("", "update-ref", "HEAD", git("", "commit-tree", git("", "write-tree"), "-p", "HEAD", "-m", "test"))
}

// removeFile removes one file of the store whose repository is in dir.
func removeFile(m *machine, dir, name string) {
	m.t.Helper()
	git := gitIn(m, dir)
	git("", "read-tree", "HEAD")
	git("0 "+strings.Repeat("0", 40)+"\t"+storeDir(m, dir)+name+"\n", "update-index", "--index-info")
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
	root := git("040000 tree "+tree+"\t"+strings.TrimSuffix(storeDir(m, dir), "/")+"\n", "mktree")
	git("", "update-ref", "HEAD", git("", "commit-tree", root, "-m", "test"))
}

func TestStoreConfigUnusable(t *testing.T) {
	t.Parallel()
	m := newAuthor(t)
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

	commitConfig(m, path, documentConfig+"name: \"scratch\"\npolicy: {default: \"optimistic\", paths: {b: \"readonly\", \"a/c\": \"exclusive\"}}\nfields: {}\n")
	if got := m.run("store", "get", "scratch"); !strings.Contains(got.stdout, "default policy\toptimistic\noverrides\ta/c=exclusive,b=readonly\n") {
		t.Errorf("store get = %+v", got)
	}
}

// stub is docstore with some operations replaced.
type stub struct {
	stores
	created    docstore.CreatedStore
	registered docstore.Registration
	replaced   docstore.ReplacedClone
	forgotten  docstore.ForgottenStore
	listed     []docstore.StoreStatus
	details    docstore.StoreDetails
	synced     docstore.Synced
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
	settings   docstore.ChangedSettings
	err        error
	// asked, when set, receives what an operation was called with.
	asked func(any)
}

// registration is the arguments of Register.
type registration struct {
	address string
	aliases map[string]string
}

func (s stub) ask(v any) {
	if s.asked != nil {
		s.asked(v)
	}
}

func (s stub) InitHosted(_ context.Context, n docstore.NewHostedStore) (docstore.CreatedStore, error) {
	s.ask(n)
	return s.created, s.err
}
func (s stub) Register(_ context.Context, address string, aliases map[string]string) (docstore.Registration, error) {
	s.ask(registration{address, aliases})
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
func (s stub) ChangeSettings(context.Context, string, func(*docstore.StoreSettings)) (docstore.ChangedSettings, error) {
	return s.settings, s.err
}
func (s stub) ReplaceClone(context.Context, string) (docstore.ReplacedClone, error) {
	return s.replaced, s.err
}
func (s stub) Sync(context.Context, ...string) (docstore.Synced, error) {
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
		Key: name + "-key", Name: name, AddressName: name, Directory: "docs", Backend: docstore.BackendGitHub,
		Repo: docstore.Repo{Host: "github.com", Owner: name, Name: "kb", ID: "1"},
	}
}

func TestHostedArguments(t *testing.T) {
	t.Parallel()
	var asked any
	st := hostedStore("acme")
	m := withStub(t, stub{
		created: docstore.CreatedStore{Store: st}, asked: func(v any) { asked = v },
	})
	const repo = "github.com/acme/kb"
	for _, test := range []struct {
		args []string
		want any
	}{
		{[]string{"init", "docs", repo, ".kb"}, docstore.NewHostedStore{Repo: repo, Directory: ".kb", Name: "docs", Schema: starterSchema()}},
		{[]string{"init", "docs", repo, "kb", "--alias", "pb"}, docstore.NewHostedStore{Repo: repo, Directory: "kb", Name: "docs", Alias: "pb", Schema: starterSchema()}},
		{[]string{"register", repo}, registration{address: repo, aliases: map[string]string{}}},
		{[]string{"register", repo, "--alias", "acme=pb", "--alias", "notes=work"}, registration{address: repo, aliases: map[string]string{"acme": "pb", "notes": "work"}}},
	} {
		asked = nil
		if got := m.run(append([]string{"store"}, test.args...)...); got.exit != 0 || !reflect.DeepEqual(asked, test.want) {
			t.Errorf("store %v = %+v, and asked docstore for %+v, want %+v", test.args, got, asked, test.want)
		}
	}
}

func TestHostedInit(t *testing.T) {
	t.Parallel()
	made := docstore.CreatedStore{Store: hostedStore("acme"), Path: "/data/acme", Commit: "0123abcd", Visibility: githost.VisibilityPrivate}
	const created = "created: store acme in the directory \"docs\" of github.com/acme/kb, commit 0123abcd\n"
	const details = "For its details, run kb store get acme\n"
	withStub(t, stub{created: made}).want("acme\n", created+details, "store", "init", "acme", "github.com/acme/kb", "docs")

	made.Visibility = githost.VisibilityPublic
	const public = "public: anyone can see the author name and email on saves and locks, and the host and document on locks\n"
	const hint = "To take no locks, see kb store init --help\n"
	withStub(t, stub{created: made}).want("acme\n", created+public+hint+details, "store", "init", "acme", "github.com/acme/kb", "docs")
	if help := newMachine(t).run("store", "init", "--help"); !strings.Contains(help.stdout, `policy: default: "optimistic"`) {
		t.Errorf("the help that the hint names does not say how to take no locks: %+v", help)
	}

	// An init that failed after it took effect still says what it made.
	err := fault.WithResult(errors.New("disk full"), made)
	got := withStub(t, stub{created: made, err: err}).run("store", "init", "acme", "github.com/acme/kb", "docs")
	has(t, got, created+public+hint, "Error: disk full")
	hasNot(t, got, "Result:", details)
	if got.stdout != "acme\n" || got.exit != 1 {
		t.Errorf("got %+v", got)
	}
	// One that failed before does not.
	if got := withStub(t, stub{err: errors.New("offline")}).run("store", "init", "acme", "github.com/acme/kb", "docs"); got.stdout != "" || strings.Contains(got.stderr, "created:") {
		t.Errorf("got %+v", got)
	}
}

// The clash is refused before the host is asked, so this runs the real docstore.
func TestHostedInitNameTaken(t *testing.T) {
	t.Parallel()
	m := newAuthor(t)
	m.store("")
	got := m.fails("CONFLICT", 5, "store", "init", "acme", "github.com/acme/kb", "docs")
	has(t, got, "run kb store init acme github.com/acme/kb docs --alias <alias>\n")
}

func TestInitNeedsADirectory(t *testing.T) {
	t.Parallel()
	got := newMachine(t).fails("INPUT_REQUIRED", 2, "store", "init", "acme", "github.com/acme/kb")
	has(t, got, "needs <dir>", "kb store init <name> <repo> <dir> ", "kb store init <name> --local ")
}

func TestRegisterAliasForm(t *testing.T) {
	t.Parallel()
	m := withStub(t, stub{asked: func(v any) { t.Errorf("docstore was asked for %+v", v) }})
	for _, given := range []string{"pb", "=pb", "acme=", "acme=pb=x"} {
		has(t, m.fails("INVALID_ARGUMENT", 2, "store", "register", "github.com/acme/kb", "--alias", given), "give --alias <store>=<alias>")
	}
	has(t, m.fails("INVALID_ARGUMENT", 2, "store", "register", "github.com/acme/kb", "--alias", "a=b", "--alias", "a=c"), "twice for store a")
}

func TestRegister(t *testing.T) {
	t.Parallel()
	document, ticket := documentKind().StoreKind, ticketKind().StoreKind
	acme, p3tk, notes := hostedStore("acme"), hostedStore("p3tk"), hostedStore("notes")
	repo := docstore.Repo{Host: "github.com", Owner: "acme", Name: "kb", ID: "1"}
	for _, st := range []*docstore.Store{&acme, &p3tk, &notes} {
		st.Repo = repo
	}
	broken := docstore.CodeStoreConfigInvalid.New("the store config is not valid", "ask the user to correct it")
	clash := fault.CodeConflict.New("a registered store has the name", "give it an alias")
	gone := docstore.CodeStoreConfigMissing.New("no directory holds store acme", "ask the user whether it was removed on purpose")
	added := func(st docstore.Store, dir string, kind docformat.StoreKind) docstore.RegisterOutcome {
		return docstore.RegisterOutcome{Store: st, Name: st.Name, Directory: dir, Kind: kind}
	}
	again := func(o docstore.RegisterOutcome) docstore.RegisterOutcome { o.Existing = true; return o }
	relocated := again(added(notes, "notes", document))
	relocated.FormerDirectory = "old"
	const acmeAdded = "added: store acme, of kind document, in the directory \"docs\"\n"

	for name, test := range map[string]struct {
		stores []docstore.RegisterOutcome
		flags  []string
		stdout string
		stderr string
		exit   int
	}{
		"every store added": {
			[]docstore.RegisterOutcome{added(acme, "docs", document), added(p3tk, ".tickets", ticket)}, nil,
			"acme\np3tk\n", acmeAdded + "added: store p3tk, of kind ticket, in the directory \".tickets\"\n", 0,
		},
		"some added": {
			[]docstore.RegisterOutcome{added(acme, "docs", document), {Directory: "bad dir", Err: broken}, {Name: "notes", Directory: "copy", Kind: document, Err: clash}}, nil,
			"acme\n", acmeAdded +
				"register_failed: directory \"bad dir\": STORE_CONFIG_INVALID: the store config is not valid; fix: ask the user to correct it\n" +
				"register_failed: directory \"copy\" (store notes): CONFLICT: a registered store has the name; fix: give it an alias\n" +
				"Error: 2 of 3 store registrations failed: directory \"bad dir\" (STORE_CONFIG_INVALID), directory \"copy\" (store notes) (CONFLICT)\n" +
				"  Code: PARTIAL_FAILURE\n  Fix:  follow the fix shown for each of: directory \"bad dir\", directory \"copy\" (store notes)\n", 1,
		},
		"none added": {
			[]docstore.RegisterOutcome{{Name: "acme", Directory: "docs", Err: clash}, {Name: "notes", Directory: "copy", Err: clash}}, nil,
			"", "register_failed: directory \"docs\" (store acme): CONFLICT: a registered store has the name; fix: give it an alias\n" +
				"register_failed: directory \"copy\" (store notes): CONFLICT: a registered store has the name; fix: give it an alias\n" +
				"Error: 2 of 2 store registrations failed: directory \"docs\" (store acme) (CONFLICT), directory \"copy\" (store notes) (CONFLICT)\n" +
				"  Code: PARTIAL_FAILURE\n  Fix:  for directory \"docs\" (store acme), directory \"copy\" (store notes): give it an alias\n", 1,
		},
		"again": {
			[]docstore.RegisterOutcome{again(added(acme, "docs", document)), relocated, added(p3tk, ".tickets", ticket)}, []string{"--alias", "acme=pb"},
			"acme\nnotes\np3tk\n", "existing: store acme\n" +
				"relocated: store notes, whose directory is now \"notes\" and was \"old\"\n" +
				"added: store p3tk, of kind ticket, in the directory \".tickets\"\n" +
				"To give store acme that alias, run kb store alias acme pb\n", 0,
		},
		"again, with one gone": {
			[]docstore.RegisterOutcome{{Store: acme, Name: "acme", Directory: "docs", Err: gone}, again(added(notes, "notes", document))}, nil,
			"acme\nnotes\n", "existing: store notes\n" +
				"register_failed: acme: STORE_CONFIG_MISSING: no directory holds store acme; fix: ask the user whether it was removed on purpose\n" +
				"Error: 1 of 2 store registrations failed: acme (STORE_CONFIG_MISSING)\n" +
				"  Code: PARTIAL_FAILURE\n  Fix:  for acme: ask the user whether it was removed on purpose\n", 1,
		},
		"the only one, gone": {
			[]docstore.RegisterOutcome{{Store: acme, Name: "acme", Directory: "docs", Err: gone}}, nil,
			"acme\n", "register_failed: acme: STORE_CONFIG_MISSING: no directory holds store acme; fix: ask the user whether it was removed on purpose\n" +
				"Error: no directory holds store acme\n  Code: STORE_CONFIG_MISSING\n  Fix:  ask the user whether it was removed on purpose\n", 78,
		},
	} {
		got := withStub(t, stub{registered: docstore.Registration{Repo: repo, Stores: test.stores}}).run(append([]string{"store", "register", "github.com/acme/kb"}, test.flags...)...)
		if want := (result{test.stdout, test.stderr, test.exit}); got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}

	// Only what was registered before is told as moved.
	moved := docstore.Registration{Repo: repo, MovedFrom: docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"},
		Stores: []docstore.RegisterOutcome{again(added(acme, "docs", document)), added(p3tk, ".tickets", ticket)}}
	got := withStub(t, stub{registered: moved}).run("store", "register", "github.com/acme/kb")
	has(t, got, "moved: store acme moved from github.com/old/kb to github.com/acme/kb;")
	hasNot(t, got, "store p3tk moved")

	// A failure after the stores were added is told with them.
	failed := withStub(t, stub{registered: moved, err: carried(errors.New("busy"), moved)}).run("store", "register", "github.com/acme/kb")
	has(t, failed, "existing: store acme\n", "added: store p3tk", "Error: busy")
	hasNot(t, failed, "Result:")
	if failed.stdout != "acme\np3tk\n" || failed.exit != 1 {
		t.Errorf("register = %+v", failed)
	}
	withStub(t, stub{err: errOffline}).fails("UPSTREAM_ERROR", 75, "store", "register", "github.com/acme/kb")
}

func TestReclone(t *testing.T) {
	t.Parallel()
	done := docstore.ReplacedClone{Store: hostedStore("acme"), Path: "/data/acme"}
	withStub(t, stub{replaced: done}).want("acme\n", "", "store", "reclone", "acme")

	done.MovedFrom = docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}
	const moved = "moved: store acme moved from github.com/old/kb to github.com/acme/kb; its document addresses are unchanged\n"
	withStub(t, stub{replaced: done}).want("acme\n", moved, "store", "reclone", "acme")

	late := withStub(t, stub{replaced: done, err: carried(fault.CodeUnknown.New("the clone is replaced, but not cleanly", "run kb sync acme"), done)}).run("store", "reclone", "acme")
	if want := (result{"acme\n", moved + "Error: the clone is replaced, but not cleanly\n  Code: UNKNOWN\n  Fix:  run kb sync acme\n", 1}); late != want {
		t.Errorf("reclone = %+v\nwant %+v", late, want)
	}

	held := docstore.CodeCheckedOut.New("acme:doc has a checkout", "copy its files elsewhere").WithDetails([2]string{"checkout_path", "/copy/doc.md"})
	has(t, withStub(t, stub{err: held}).fails("CHECKED_OUT", 5, "store", "reclone", "acme"), "Checkout path: /copy/doc.md", "copy its files elsewhere")

	l := newLibrary(t, "scratch")
	id := l.add("scratch:doc", "# Doc\n")
	before := gitIn(l.machine, l.dirs["scratch"])("", "rev-parse", "HEAD")
	has(t, l.fails("INVALID_ARGUMENT", 2, "store", "reclone", "scratch"), "its only copy")
	if now := gitIn(l.machine, l.dirs["scratch"])("", "rev-parse", "HEAD"); now != before {
		t.Errorf("the head went from %s to %s", before, now)
	}
	l.want("# Doc\n", "", "get", id)
}

// The command in the hint of a forget gives the store its alias again.
func TestForgetHintRegistersAgain(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	st.Alias = "pb"
	var asked any
	m := withStub(t, stub{
		forgotten: docstore.ForgottenStore{Store: st, Path: "/data/acme"}, listed: []docstore.StoreStatus{{Store: st}},
		registered: docstore.Registration{Stores: []docstore.RegisterOutcome{{Store: st, Name: "acme"}}}, asked: func(v any) { asked = v },
	})
	_, hint, _ := strings.Cut(m.run("store", "forget", "pb").stderr, "run kb ")
	hint, _, _ = strings.Cut(hint, ", ")
	if got := m.run(strings.Fields(hint)...); got.exit != 0 || got.stdout != "acme\n" {
		t.Errorf("kb %s = %+v", hint, got)
	}
	if want := (registration{"github.com/acme/kb", map[string]string{"acme": "pb"}}); !reflect.DeepEqual(asked, want) {
		t.Errorf("registered %+v, want %+v", asked, want)
	}
}

func TestStoresOfEveryKind(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.other("p3tk", ticketKind())
	l.want("acme\tdocument\tacme\np3tk\tticket\tp3tk\n", "", "store", "list", "--fields", "name,kind,directory")
	l.want("acme\tok\t\np3tk\tok\t\n", "", "sync")
	l.want("acme\np3tk\n", "", "reindex")
	l.want("", healthy, "doctor")
	l.want("p3tk\n", "", "store", "alias", "p3tk", "tickets")
	path := l.path("store", "config", "checkout", "tickets")
	l.want("p3tk:.config\tlive\n", "", "checkout", "--fields", "address,state")
	l.want("p3tk:.config\n", "removed: checkout of p3tk:.config\n", "discard", path)
	l.want("p3tk\n", "removed: store p3tk from this machine\nremoved: the only copy of its documents, at "+l.dirs["p3tk"]+"\n", "store", "forget", "p3tk", "--force")
}

func TestStoreOfUnknownKind(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	commitFile(l.machine, l.dirs["acme"], "config.cue", "junk")
	got := l.run("store", "list", "--fields", "name,kind,directory")
	if got.stdout != "acme\t\tacme\n" || got.exit != 0 {
		t.Errorf("store list = %+v", got)
	}
	has(t, got, "incomplete: the kind of store acme is not known: STORE_CONFIG_INVALID: ")
	l.want("acme\n", "", "store", "list", "--fields", "name")
	got = l.run("store", "get", "acme")
	has(t, got, "incomplete: the kind and policies of store acme are not known: STORE_CONFIG_INVALID: ")
	if !strings.HasSuffix(got.stdout, "kind\t\ndirectory\tacme\n") || got.exit != 0 {
		t.Errorf("store get = %+v", got)
	}
}

func TestSyncNamesUnregisteredStores(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	all := docstore.Synced{
		Stores: []docstore.SyncOutcome{{Store: st}},
		Unregistered: []docstore.UnregisteredStore{{
			Repo: st.Repo, Name: "p3tk", Directory: ".tickets", Kind: ticketKind().StoreKind,
			Fix: "ask the user whether to add the store to this machine; only if they want it, run kb store register github.com/acme/kb",
		}},
	}
	withStub(t, stub{synced: all}).want("acme\tok\t\n",
		"unregistered: directory \".tickets\" of github.com/acme/kb holds a store named p3tk, of kind ticket, and this machine has no store registered from that directory; what to do about it is the user's decision: "+
			all.Unregistered[0].Fix+"\n", "sync")

	// A copy has the name of the registered store, which is on this machine.
	all.Unregistered = []docstore.UnregisteredStore{{
		Repo: st.Repo, Name: "acme", Directory: "docs-old", Kind: documentKind().StoreKind,
		Fix: "store acme stays registered from docs, so of docs and docs-old the others are the copies: ask the user to confirm that",
	}}
	got := withStub(t, stub{synced: all}).run("sync")
	has(t, got, "unregistered: directory \"docs-old\" of github.com/acme/kb holds a store named acme, of kind document, ", "the user's decision: "+all.Unregistered[0].Fix+"\n")
	hasNot(t, got, "not on this machine")

	all.Unregistered, all.UnregisteredErr = nil, errors.New("search github.com/acme/kb for stores: disk full")
	withStub(t, stub{synced: all}).want("acme\tok\t\n",
		"incomplete: directories that hold an unregistered store may be missing from what this names: search github.com/acme/kb for stores: disk full\n", "sync")
}

func TestForgetHosted(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	s := stub{forgotten: docstore.ForgottenStore{Store: st, Path: "/data/acme"}, listed: []docstore.StoreStatus{{Store: st}}}
	const gone = "removed: store acme from this machine\n"
	const others = ", which also adds every other store of the repository that is not registered here\n"
	withStub(t, s).want("acme\n", gone+"To add it again, run kb store register github.com/acme/kb"+others, "store", "forget", "acme")

	aliased := s
	aliased.forgotten.Store.Alias = "pb"
	has(t, withStub(t, aliased).run("store", "forget", "acme"), "run kb store register github.com/acme/kb --alias acme=pb"+others)

	s.err = fault.WithResult(errors.New("busy"), s.forgotten)
	got := withStub(t, s).run("store", "forget", "acme")
	has(t, got, gone+"Files may remain at /data/acme\n", "Error: busy")
	hasNot(t, got, "To add it again", "Result:")
	if got.stdout != "acme\n" || got.exit != 1 {
		t.Errorf("got %+v", got)
	}

	// The repository stays for another store of it.
	s.forgotten.Path = ""
	s.err = fault.WithResult(errors.New("busy"), s.forgotten)
	got = withStub(t, s).run("store", "forget", "acme")
	has(t, got, gone+"Some of its files may remain; the repository stays")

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
			got := withStub(t, stub{synced: docstore.Synced{Stores: test.outcomes}}).run("sync")
			if got.stdout != test.stdout || got.exit != test.exit {
				t.Errorf("got %+v, want exit %d and stdout %q", got, test.exit, test.stdout)
			}
			has(t, got, test.stderr...)
		})
	}

	moved := outcome("a", nil)
	moved.MovedFrom = docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}
	has(t, withStub(t, stub{synced: docstore.Synced{Stores: []docstore.SyncOutcome{moved}}}).run("sync"), "moved: store a moved from github.com/old/kb")

	// What stopped them all is the error, beside the stores already tried.
	tried := docstore.Synced{Stores: []docstore.SyncOutcome{outcome("a", expired)}}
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
		created: docstore.CreatedStore{Store: st}, registered: docstore.Registration{Stores: []docstore.RegisterOutcome{{Store: st, Name: "acme"}}}, replaced: docstore.ReplacedClone{Store: st},
		synced: docstore.Synced{Stores: []docstore.SyncOutcome{{Store: st}}}, reindexed: []docstore.ReindexOutcome{{Store: st}},
	})
	for _, args := range [][]string{
		{"store", "init", "acme", "github.com/acme/kb", "docs", "--alias", "work"}, {"store", "register", "github.com/acme/kb", "--alias", "acme=work"}, {"store", "reclone", "work"},
		{"sync"}, {"reindex"},
	} {
		has(t, m.run(args...), "aliased: work is this machine's alias for store acme (github.com/acme/kb)")
	}
}
