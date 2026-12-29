package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/interrupt"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
)

// path runs a command that succeeds and returns the path it prints.
func (m *machine) path(args ...string) string {
	m.t.Helper()
	got := m.run(args...)
	path := strings.TrimSuffix(got.stdout, "\n")
	if got.exit != 0 || !filepath.IsAbs(path) {
		m.t.Fatalf("kb %s = %+v, want a path", strings.Join(args, " "), got)
	}
	return path
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	return string(must(os.ReadFile(path))(t))
}

// commits counts the commits of the store acme.
func (l *library) commits() string {
	return gitIn(l.machine, l.dirs["acme"])("", "rev-list", "--count", "HEAD")
}

func TestCreateEditCheckin(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	before := l.commits()
	made := l.run("create", "acme:designs/go-style", "--meta", "tags=b", "--meta", "tags=a=c", "--meta", "status=draft")
	path := strings.TrimSuffix(made.stdout, "\n")
	id, _, _ := strings.Cut(filepath.Base(path), "-")
	has(t, made, "checked_out: "+id+", policy exclusive\n", "\nTo save it, run kb checkin "+path+"\n",
		"new: document "+id+" has no address until its checkin\n", "staged: the next checkin commits the staged metadata status, tags; kb meta get "+id+" shows")
	hasNot(t, made, "acme:")
	if got := read(t, path); got != "# Go style\n" {
		t.Errorf("scaffold = %q", got)
	}

	// Another create of the name is another document.
	other := l.path("create", "acme:designs/go-style")
	if other == path {
		t.Errorf("two creates share %s", path)
	}
	got := l.run("discard", filepath.Dir(other))
	otherID, _, _ := strings.Cut(filepath.Base(other), "-")
	if got.stdout != otherID+"\n" || got.exit != 0 {
		t.Errorf("discard = %+v, want the id", got)
	}
	has(t, got, "removed: checkout of "+otherID+"\nnew: document "+otherID+" was never saved\n")
	hasNot(t, got, "staged:")
	if now := l.commits(); now != before {
		t.Errorf("a discarded create left commits: %s, then %s", before, now)
	}

	write(t, path, "# Go\n\nedited\n")
	l.cwd = filepath.Dir(path)
	got = l.run("checkin", filepath.Base(path))
	if got.stdout != "acme:designs/go-style\n" || got.exit != 0 {
		t.Errorf("checkin = %+v", got)
	}
	head := gitIn(l.machine, l.dirs["acme"])("", "rev-parse", "HEAD")
	if got.stderr != "committed: "+head[:7]+", with the staged metadata status, tags\n" {
		t.Errorf("stderr = %q", got.stderr)
	}
	l.want("# Go\n\nedited\n", "", "get", "acme:designs/go-style")
	l.want("b\na=c\n", "", "meta", "get", id, "tags")
	has(t, l.fails("NOT_FOUND", 3, "checkin", path), "run kb checkout for the paths")
	has(t, l.fails("NOT_FOUND", 3, "discard", path), "run kb checkout for the paths")
	hasNot(t, l.fails("NOT_FOUND", 3, "checkin", path), "Kept:", "Result:")
}

func TestCreateArguments(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:notes/held", "# Held\n")
	draft := l.checkoutNew("acme:notes/draft")
	l.stdin = "# X\n"
	for _, name := range []string{"held", id, "acme@v1:notes/x", "./notes/x"} {
		l.fails("INVALID_ARGUMENT", 2, "create", name)
	}
	l.fails("INPUT_REQUIRED", 2, "create")
	has(t, l.fails("NAME_TAKEN", 5, "create", "acme:notes/held"), "kb get acme:notes/held", "choose another name")

	for _, test := range []struct {
		code string
		exit int
		meta []string
	}{
		{"INVALID_ARGUMENT", 2, []string{"status"}},
		{"INVALID_ARGUMENT", 2, []string{"=draft"}},
		{"INVALID_ARGUMENT", 2, []string{""}},
		{"INVALID_ARGUMENT", 2, []string{"status=draft", "status=accepted"}},
		{"INVALID_ARGUMENT", 2, []string{"nosuch=x"}},
		{"INVALID_ARGUMENT", 2, []string{"order=a1"}},
		{"INVALID_ARGUMENT", 2, []string{"aliases=x"}},
		{"INVALID_ARGUMENT", 2, []string{"created=x"}},
		{"INVALID_ARGUMENT", 2, []string{"title=x"}},
		{"INVALID_VALUE", 2, []string{"status=bad"}},
		{"INVALID_VALUE", 2, []string{"tags=a,,b"}},
		{"INVALID_VALUE", 2, []string{"tags=a,"}},
		{"INVALID_VALUE", 2, []string{"tags= "}},
		{"INVALID_VALUE", 2, []string{"tags=a", "tags="}},
		{"NOT_FOUND", 3, []string{"related=acme:nosuch"}},
		{"UNREGISTERED", 5, []string{"related=" + draft.ID}},
	} {
		for _, file := range [][]string{nil, {"--file", "-"}} {
			args := append([]string{"create", "acme:x"}, file...)
			for _, m := range test.meta {
				args = append(args, "--meta", m)
			}
			l.fails(test.code, test.exit, args...)
		}
	}
	if left := must(l.docs.ListCheckouts(context.Background()))(t); len(left) != 1 {
		t.Errorf("refused creates left checkouts: %+v", left)
	}
}

func (l *library) checkoutNew(address string) docstore.Checkout {
	l.t.Helper()
	return must(l.docs.Create(context.Background(), address))(l.t)
}

func TestCreateWithBody(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	before := l.commits()
	l.stdin = "# From stdin\n"
	got := l.run("create", "acme:doc", "--file", "-", "--meta", "status=draft", "--meta", "tags=a", "--meta", "tags= b ", "--meta", "summary=-")
	if got.stdout != "acme:doc\n" || got.exit != 0 {
		t.Errorf("create = %+v", got)
	}
	has(t, got, "committed: ", "with the staged metadata status, summary, tags\n")
	hasNot(t, got, "new:", "staged:", "checked_out:")
	l.want("# From stdin\n", "", "get", "acme:doc")
	l.want("a\nb\n", "", "meta", "get", "acme:doc", "tags")
	l.want("-\n", "", "meta", "get", "acme:doc", "summary")
	if now := l.commits(); before != "1" || now != "2" {
		t.Errorf("commits went from %s to %s, want one more", before, now)
	}

	write(t, filepath.Join(l.home, "body.md"), "# File\n")
	if got := l.run("create", "acme:file", "--file", "body.md"); got.stdout != "acme:file\n" || got.exit != 0 {
		t.Errorf("create = %+v", got)
	}
	l.want("# File\n", "", "get", "acme:file")
	has(t, l.fails("NOT_FOUND", 3, "create", "acme:other", "--file", "nosuch.md"), filepath.Join(l.home, "nosuch.md"))
	l.fails("INVALID_ARGUMENT", 2, "create", "acme:other", "--file", ".")

	// Empty text is most often a failed command before the pipe.
	l.stdin = ""
	write(t, filepath.Join(l.home, "empty.md"), "")
	before = l.commits()
	for _, file := range []string{"-", "empty.md"} {
		has(t, l.fails("INVALID_ARGUMENT", 2, "create", "acme:other", "--file", file), "the text given to --file is empty", "leave out --file")
	}
	if now := l.commits(); now != before {
		t.Errorf("empty text was committed: %s commits, then %s", before, now)
	}
	if left := must(l.docs.ListCheckouts(context.Background()))(t); len(left) != 0 {
		t.Errorf("empty text left checkouts: %+v", left)
	}
	l.stdin = "\n"
	if got := l.run("create", "acme:other", "--file", "-"); got.stdout != "acme:other\n" || got.exit != 0 {
		t.Errorf("create = %+v, want any text but none to be taken", got)
	}
}

func TestCreateSplitsItems(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	first, second := l.add("acme:first", "# First\n"), l.add("acme:second", "# Second\n")
	meta := []string{"--meta", "tags=a,b", "--meta", "tags=c", "--meta", "summary=one, two", "--meta", "related=acme:first, " + second}
	saves := func(address string, args ...string) {
		t.Helper()
		l.commitsStaged(address, "related, summary, tags", args...)
		for field, want := range map[string]string{"tags": "a\nb\nc\n", "summary": "one, two\n", "related": first + "\n" + second + "\n"} {
			l.want(want, "", "meta", "get", address, field)
		}
	}
	l.stdin = "# Doc\n"
	saves("acme:whole", append([]string{"create", "acme:whole", "--file", "-"}, meta...)...)

	before := l.head()
	path := l.path(append([]string{"create", "acme:edited"}, meta...)...)
	id, _, _ := strings.Cut(filepath.Base(path), "-")
	has(t, l.run("meta", "get", id, "tags", "--staged"), "staged: the next checkin sets tags to a,b,c\n")
	if l.head() != before {
		t.Error("a create without --file made a commit")
	}
	write(t, path, "# Edited\n\ntext\n")
	saves("acme:edited", "checkin", path)
}

// A checkin that is refused once the checkout exists must not lose the body.
func TestCreateWithBodyRefused(t *testing.T) {
	t.Parallel()
	co := docstore.CheckedIn{CheckoutInfo: docstore.CheckoutInfo{Store: hostedStore("acme"), ID: "abcdefghjk", Ckid: "k123", New: true, Path: "/copy/doc.md"}}
	err := fault.CodePermissionDenied.New("the token cannot write", "ask the user for one that can").WithDetails([2]string{"kept", "checkout, staged row, lock"})
	m := withStub(t, stub{checkedIn: co, err: fault.WithResult(err, co)})
	m.stdin = "# Doc\n"
	got := m.run("create", "acme:doc", "--file", "-")
	if got.stdout != "/copy/doc.md\n" || got.exit != 4 {
		t.Errorf("create = %+v", got)
	}
	has(t, got, "PERMISSION_DENIED", "Kept: checkout, staged row, lock")
}

// blocked is a stdin that never ends.
type blocked struct{ reading chan struct{} }

func (b blocked) Read([]byte) (int, error) {
	close(b.reading)
	select {}
}

func TestInterruptedStdin(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	stdin := blocked{make(chan struct{})}
	go func() { <-stdin.reading; cancel() }()
	if _, err := readAll(ctx, stdin); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestCreateFromPipe(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	pipe := filepath.Join(l.home, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&interrupt.Error{Signal: syscall.SIGTERM})
	interrupted := func(name string) {
		t.Helper()
		got := l.runContext(ctx, "create", "acme:doc", "--file", pipe)
		if got.stdout != "" || !strings.Contains(got.stderr, "INTERRUPTED") {
			t.Errorf("%s: got %+v, want an INTERRUPTED block", name, got)
		}
	}
	interrupted("no writer")

	// Opened for both, so that neither this open nor the one in kb waits.
	writer := must(os.OpenFile(pipe, os.O_RDWR, 0))(t)
	interrupted("a silent writer")
	// Closing the last writer also ends the reads those two commands left.
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	// A new pipe, since a read left on the first could take this text.
	pipe = filepath.Join(l.home, "written")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	wrote := make(chan error, 1)
	go func() { wrote <- os.WriteFile(pipe, []byte("# Doc\n"), 0) }()
	if got := l.run("create", "acme:doc", "--file", pipe); got.stdout != "acme:doc\n" || got.exit != 0 {
		t.Errorf("create = %+v", got)
	}
	if err := <-wrote; err != nil {
		t.Error(err)
	}
	if got := l.run("get", "acme:doc"); got.stdout != "# Doc\n" {
		t.Errorf("get = %+v", got)
	}
}

func TestCheckout(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:designs/go-style", "# Go\n")
	got := l.run("checkout", "go-sty")
	path := strings.TrimSuffix(got.stdout, "\n")
	if got.stderr != "checked_out: acme:designs/go-style, found by a fragment, policy exclusive\nTo save it, run kb checkin "+path+"\n" {
		t.Errorf("stderr = %q", got.stderr)
	}
	if read(t, path) != "# Go\n" {
		t.Errorf("copy = %q", read(t, path))
	}
	held := l.fails("CHECKED_OUT", 5, "checkout", id)
	has(t, held, "Checkout path: "+path, "Age:", "if this session holds the checkout, run kb checkin <path>", "report the path and age to the user (run kb checkout)")

	// Nothing changed: the checkout ends with no commit.
	before := l.commits()
	l.want("acme:designs/go-style\n", "unchanged: nothing to commit; the checkout has ended\n",
		"checkin", path)
	if now := l.commits(); now != before {
		t.Errorf("commits = %s, want %s", now, before)
	}

	l.fails("INVALID_ARGUMENT", 2, "checkout", "acme@v1:designs/go-style")
	l.fails("NOT_FOUND", 3, "checkout", "nosuch")
	has(t, l.fails("INVALID_ARGUMENT", 2, "checkout", ""), "the document is empty")
	has(t, l.fails("INVALID_ARGUMENT", 2, "checkout", "acme:designs/go-style", "--fields", "id"), "--fields")
}

func TestCheckoutOfAnUnregisteredFile(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	commitFile(l.machine, l.dirs["acme"], "notes/by-hand.md", "# By hand\n")
	path := l.path("checkout", "acme:notes/by-hand")
	if listed := l.run("checkout"); !strings.Contains(listed.stdout, "\tlive\t") || listed.stderr != "" {
		t.Errorf("checkout = %+v, want a live row and no new: notice", listed)
	}
	got := l.run("checkin", path)
	if got.stdout != "acme:notes/by-hand\n" || got.exit != 0 {
		t.Errorf("checkin = %+v", got)
	}
	has(t, got, "committed: ")
	if id := l.run("meta", "get", "acme:notes/by-hand", "id"); len(id.stdout) < 2 {
		t.Errorf("the document has no id: %+v", id)
	}
}

func TestCheckoutPathArguments(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", "# Doc\n")
	path := l.path("checkout", "acme:doc")
	l.cwd = filepath.Dir(path)
	for _, command := range [][]string{{"checkin"}, {"discard"}, {"diff"}, {"attach"}} {
		file := []string{}
		if command[0] == "attach" {
			file = []string{"x.png"}
		}
		l.fails("INPUT_REQUIRED", 2, command...)
		for _, name := range []string{"acme:doc", "acme:.config", id, ""} {
			has(t, l.fails("INVALID_ARGUMENT", 2, append(append(command, name), file...)...), "run kb checkout for the paths")
		}
	}
	if len(must(l.docs.ListCheckouts(context.Background()))(t)) != 1 {
		t.Error("a refused command ended the checkout")
	}
	l.cwd = filepath.Dir(l.cwd)
	if got := l.run("discard", "./"+filepath.Base(filepath.Dir(path))+"/any"); got.stdout != "acme:doc\n" || got.exit != 0 {
		t.Errorf("discard = %+v", got)
	}
}

func TestListedStates(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.want("", "", "checkout")
	l.add("acme:live", "# Live\n")
	l.add("acme:lost", "# Lost\n")
	live, lost := l.checkout("acme:live"), l.checkout("acme:lost")
	fresh, gone := l.checkoutNew("acme:fresh"), l.checkoutNew("acme:gone")
	cfg := must(l.docs.CheckoutConfig(context.Background(), "acme"))(t)
	for _, co := range []docstore.Checkout{lost, gone} {
		must(l.docs.ForceRelease(context.Background(), docstore.Input{Text: co.ID}))(t)
	}
	got := l.run("checkout", "--fields", "address,id,state,path")
	want := "acme:live\t" + live.ID + "\tlive\t" + live.Path + "\nacme:lost\t" + lost.ID + "\tstale\t" + lost.Path + "\n" +
		"\t" + fresh.ID + "\tnew\t" + fresh.Path + "\n\t" + gone.ID + "\tstale\t" + gone.Path + "\n" +
		"acme:.config\t\tlive\t" + cfg.Path + "\n"
	if got.stdout != want || got.exit != 0 {
		t.Errorf("got  %q\nwant %q", got.stdout, want)
	}
	has(t, got, "new: document "+fresh.ID, "new: document "+gone.ID)
	if strings.Count(got.stderr, "\n") != 2 {
		t.Errorf("stderr = %q, want two notices", got.stderr)
	}
	l.fails("INVALID_FIELDS", 2, "checkout", "--fields", "holder")
}

func TestListedStateOrder(t *testing.T) {
	t.Parallel()
	st := hostedStore("acme")
	st.Alias, st.AddressName = "work", "work"
	address := must(docaddress.Parse("work:doc"))(t)
	doc := docstore.CheckoutInfo{Store: st, Address: address, ID: "id", Path: "/p"}
	fresh := docstore.CheckoutInfo{Store: st, ID: "id", New: true, Path: "/p"}
	cfg := docstore.CheckoutInfo{Store: st, Config: true, Path: "/p"}
	cause := errors.New("the host is down")
	const aliased = "aliased: "
	for name, test := range map[string]struct {
		listed  docstore.CheckoutStatus
		row     string
		notices []string
	}{
		"unfinished": {docstore.CheckoutStatus{CheckoutInfo: fresh, Unfinished: true, StaleErr: cause}, "\tid\tunfinished\t1m\t/p\n", []string{"new: "}},
		"missing":    {docstore.CheckoutStatus{CheckoutInfo: fresh, Missing: true, StaleErr: cause}, "\tid\tmissing\t1m\t/p\n", []string{"new: "}},
		"both":       {docstore.CheckoutStatus{CheckoutInfo: doc, Missing: true, Stale: true}, "work:doc\tid\tstale\t1m\t/p\n", []string{aliased}},
		"unknown":    {docstore.CheckoutStatus{CheckoutInfo: fresh, StaleErr: cause}, "\tid\tunknown\t1m\t/p\n", []string{"new: ", "incomplete: "}},
		"stale":      {docstore.CheckoutStatus{CheckoutInfo: fresh, Stale: true}, "\tid\tstale\t1m\t/p\n", []string{"new: "}},
		"new":        {docstore.CheckoutStatus{CheckoutInfo: fresh}, "\tid\tnew\t1m\t/p\n", []string{"new: "}},
		"live":       {docstore.CheckoutStatus{CheckoutInfo: doc}, "work:doc\tid\tlive\t1m\t/p\n", []string{aliased}},
		"config":     {docstore.CheckoutStatus{CheckoutInfo: cfg, StaleErr: cause}, "work:.config\t\tunknown\t1m\t/p\n", []string{"incomplete: whether the checkout at /p is stale is not known, so treat it as live: the host is down", aliased}},
		"unwritable": {docstore.CheckoutStatus{CheckoutInfo: docstore.CheckoutInfo{Store: st, ID: "id", Path: "/p"}}, "\tid\tlive\t1m\t/p\n", nil},
	} {
		test.listed.Age = time.Minute
		got := withStub(t, stub{checkouts: []docstore.CheckoutStatus{test.listed}}).run("checkout")
		if got.stdout != test.row || got.exit != 0 || strings.Count(got.stderr, "\n") != len(test.notices) {
			t.Errorf("%s: got %+v, want %q and %d notices", name, got, test.row, len(test.notices))
		}
		has(t, got, test.notices...)
	}
}

func TestMissingCheckouts(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	doc, fresh := l.checkout("acme:doc"), l.checkoutNew("acme:fresh")
	cfg := must(l.docs.CheckoutConfig(context.Background(), "acme"))(t)
	remove := func(path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	remove(filepath.Dir(doc.Path))
	if fix := row(t, l.run("doctor"), "warning", "MISSING_CHECKOUT", "acme:doc"); !strings.Contains(fix, "kb discard ") {
		t.Errorf("row %q does not say how to discard the checkout", fix)
	}
	remove(fresh.Path)
	remove(cfg.Path)
	want := "acme:doc\tmissing\n\tmissing\nacme:.config\tmissing\n"
	if got := l.run("checkout", "--fields", "address,state"); got.stdout != want || got.exit != 0 {
		t.Errorf("checkout = %+v, want %q", got, want)
	}
}

// setPolicy commits a config.cue that gives the store acme another policy.
func (l *library) setPolicy(policy string) {
	l.t.Helper()
	source := l.run("store", "config", "get", "acme").stdout
	commitFile(l.machine, l.dirs["acme"], docformat.ConfigFile, source+"\npolicy: default: \""+policy+"\"\n")
}

func TestStoreConfigCheckout(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	got := l.run("store", "config", "checkout", "acme")
	path := strings.TrimSuffix(got.stdout, "\n")
	if got.stderr != "checked_out: acme:.config\nTo save it, run kb checkin "+path+"\n" {
		t.Errorf("stderr = %q", got.stderr)
	}
	l.fails("CHECKED_OUT", 5, "store", "config", "checkout", "acme")
	has(t, l.fails("INVALID_ARGUMENT", 2, "attach", path, path), "config checkout")
	source := read(t, path)

	for _, bad := range []string{source + "junk", strings.Replace(source, "acme", "other", 1), source + "\ndriver: \"git\"\n"} {
		write(t, path, bad)
		refused := l.run("checkin", path)
		if refused.stdout != path+"\n" || refused.exit != 2 || read(t, path) != bad {
			t.Errorf("checkin = %+v, want the copy kept", refused)
		}
		has(t, refused, "Code: CONFIG_REJECTED")
	}

	write(t, path, source+"\npolicy: default: \"optimistic\"\n")
	if d := l.run("diff", path); !strings.Contains(d.stdout, "+policy: default: \"optimistic\"") || d.stderr != "" {
		t.Errorf("diff = %+v", d)
	}
	saved := l.run("checkin", path)
	if saved.stdout != "acme:.config\n" || saved.exit != 0 {
		t.Errorf("checkin = %+v", saved)
	}
	has(t, saved, "committed: ")
	has(t, l.run("checkout", "acme:doc"), "policy optimistic")

	path = l.path("store", "config", "checkout", "acme")
	l.want("acme:.config\n", "removed: checkout of acme:.config\n", "discard", path)
}

// An invalid config refuses every write but the checkout that corrects it.
func TestCorrectAnInvalidConfig(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	source := l.run("store", "config", "get", "acme").stdout
	commitFile(l.machine, l.dirs["acme"], docformat.ConfigFile, "junk")
	has(t, l.fails("STORE_CONFIG_INVALID", 78, "checkout", "acme:doc"), "run kb store config checkout acme")
	l.fails("STORE_CONFIG_INVALID", 78, "create", "acme:x")
	path := l.path("store", "config", "checkout", "acme")
	write(t, path, source)
	if got := l.run("checkin", path); got.exit != 0 {
		t.Errorf("checkin = %+v", got)
	}
	l.path("checkout", "acme:doc")

	removeFile(l.machine, l.dirs["acme"], docformat.ConfigFile)
	l.fails("STORE_CONFIG_MISSING", 78, "create", "acme:x")
}

func TestAgentRootUnwritable(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("needs a directory mode that stops a write")
	}
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	root := filepath.Join(l.home, ".agents")
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o500); err != nil {
		t.Fatal(err)
	}
	has(t, l.fails("AGENT_ROOT_UNWRITABLE", 78, "checkout", "acme:doc"), "cannot write files under "+root+",", "ask the user to create "+root)
	has(t, l.fails("AGENT_ROOT_UNWRITABLE", 78, "create", "acme:new"), root)
}
