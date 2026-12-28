package cli

import (
	"context"
	"os"
	"path/filepath"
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

const lines = "one\ntwo\nthree\nfour\nfive\nsix\nseven\n"

// refused runs a checkin that is refused and checks that it prints the path of
// the file kept, the code, and the exit.
func (l *library) refused(path, code string, exit int) result {
	l.t.Helper()
	got := l.run("checkin", path)
	if got.stdout != path+"\n" || got.exit != exit || !strings.Contains(got.stderr, " "+code+"\n") {
		l.t.Errorf("checkin = %+v, want %s, %s, and exit %d", got, path, code, exit)
	}
	if strings.Contains("\n"+got.stderr, "\ncommitted:") {
		l.t.Errorf("stderr %q says that a commit was made", got.stderr)
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		l.t.Errorf("the checkout is gone: %v", err)
	}
	return got
}

// setRow replaces text in the committed row of a document, as a write made
// outside kb.
func (l *library) setRow(store, id, from, to string) {
	l.t.Helper()
	file := must(docformat.RowPath(id))(l.t)
	row := gitIn(l.machine, l.dirs[store])("", "show", "HEAD:.docstore/"+file)
	if !strings.Contains(row, from) {
		l.t.Fatalf("row %q has no %q", row, from)
	}
	commitFile(l.machine, l.dirs[store], file, strings.Replace(row, from, to, 1)+"\n")
}

func TestCheckinRebasesClean(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines)
	l.setPolicy("optimistic")
	path := l.path("checkout", "acme:doc")
	write(t, path, strings.Replace(lines, "one", "mine", 1))
	commitFile(l.machine, l.dirs["acme"], id+"-doc.md", strings.Replace(lines, "seven", "theirs", 1))

	got := l.refused(path, "REBASED", 5)
	has(t, got, "rebased: clean\nrebased: the checkout now holds the head's changes too\n", "kb diff "+path, "Kept: checkout\n")
	hasNot(t, got, "To review the rebase")
	d := l.run("diff", path)
	if !strings.Contains(d.stdout, "+mine\n") || strings.Contains(d.stdout, "+theirs\n") || d.stderr != "" || d.exit != 0 {
		t.Errorf("diff = %+v, want only this checkout's change over the new base", d)
	}
	if again := l.run("checkin", path); again.stdout != "acme:doc\n" || again.exit != 0 {
		t.Errorf("checkin = %+v", again)
	}
	l.want("mine\ntwo\nthree\nfour\nfive\nsix\ntheirs\n", "", "get", "acme:doc")
}

func TestCheckinConflicts(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines)
	l.attach("acme:doc", "shot.png", "\x00base")
	path := l.path("checkout", "acme:doc")
	shot := id + "-att-shot.png"
	write(t, path, strings.Replace(lines, "one", "mine", 1))
	write(t, filepath.Join(filepath.Dir(path), shot), "\x00mine")
	removeFile(l.machine, l.dirs["acme"], id+"-doc.md")
	commitFile(l.machine, l.dirs["acme"], id+"-renamed.md", strings.Replace(lines, "one", "theirs", 1))
	commitFile(l.machine, l.dirs["acme"], shot, "\x00theirs")

	got := l.run("checkin", path)
	path = filepath.Join(filepath.Dir(path), id+"-renamed.md")
	if got.stdout != path+"\n" || got.exit != 5 {
		t.Errorf("checkin = %+v, want the new path %s", got, path)
	}
	has(t, got, "rebased: conflicted in "+id+"-renamed.md, "+shot+"\n", "rebased: the other version of each file kb did not overwrite is at ", "rebased: the document was renamed at the head, and its file is now "+path+"\n", "Code:  CONFLICTED", "Files: "+id+"-renamed.md,"+shot)
	_, after, _ := strings.Cut(got.stderr, " is at ")
	theirs, _, _ := strings.Cut(after, "\n")
	if read(t, theirs) != "\x00theirs" {
		t.Errorf("the head's copy at %s holds %q", theirs, read(t, theirs))
	}

	before := l.commits()
	has(t, l.refused(path, "CONFLICT_MARKERS", 2), "remove the markers")
	if now := l.commits(); now != before {
		t.Error("a checkin with markers was committed")
	}
	write(t, path, lines)
	if got := l.run("checkin", path); got.stdout != "acme:renamed\n" || got.exit != 0 {
		t.Errorf("checkin = %+v", got)
	} else {
		has(t, got, "attachments replaced: "+shot)
	}
}

func TestCheckinRowConflict(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines, docstore.FieldValue{Field: "status", Value: "draft"})
	path := l.path("checkout", "acme:doc")
	l.set(id, "status", "accepted")
	l.setRow("acme", id, `"draft"`, `"superseded"`)
	got := l.refused(path, "ROW_CONFLICT", 5)
	has(t, got, "Fields: status", `Status: head "superseded", staged "accepted"`, "kb meta get acme:doc", "Kept:   checkout, staged row, lock")
	hasNot(t, got, "rebased:")
	if again := l.run("checkin", path); again.exit != 0 {
		t.Errorf("checkin = %+v", again)
	}
	l.want("accepted\n", "", "meta", "get", id, "status")
}

func TestCheckinAttachments(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:art", "# Doc\n")
	l.attach("acme:art", "old.png", "old")
	l.attach("acme:art", "kept.png", "kept")
	dir := filepath.Dir(l.path("checkout", "acme:art"))
	write(t, filepath.Join(l.home, "New One.png"), "new")
	for range 2 {
		l.want("![new-one.png]("+id+"-att-new-one.png)\n", "", "attach", dir, "New One.png")
	}
	l.want("[notes.txt]("+id+"-att-notes.txt)\n", "", "attach", dir, "New One.png", "--name", "notes.txt")
	write(t, filepath.Join(l.home, "New One.png"), "other")
	has(t, l.fails("NAME_TAKEN", 5, "attach", dir, "New One.png"), "--name <name>.<extension>", "overwrite "+dir)
	l.fails("NOT_FOUND", 3, "attach", dir, "nosuch.png")
	l.fails("INVALID_ARGUMENT", 2, "attach", dir, "")
	write(t, filepath.Join(dir, id+"-att-kept.png"), "changed")
	if err := os.Remove(filepath.Join(dir, id+"-att-old.png")); err != nil {
		t.Fatal(err)
	}
	got := l.run("checkin", dir)
	if got.exit != 0 {
		t.Errorf("checkin = %+v", got)
	}
	has(t, got, "; attachments added: "+id+"-att-new-one.png, "+id+"-att-notes.txt; attachments replaced: "+id+"-att-kept.png; attachments removed: "+id+"-att-old.png\n")
}

func TestDiff(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines)
	path := l.path("checkout", "acme:doc")
	l.want("", "unchanged: neither the files nor the metadata changed, so a checkin would commit nothing\n", "diff", path)
	l.set(id, "status", "draft")
	l.want("", "staged: the next checkin commits the staged metadata status; kb meta get acme:doc shows the values\n", "diff", path)
	write(t, path, strings.Replace(lines, "one", "mine", 1))
	write(t, filepath.Join(filepath.Dir(path), id+"-att-x.png"), "\x00")
	got := l.run("diff", path)
	for _, part := range []string{"--- a/" + id + "-doc.md", "-one\n+mine\n", "Binary files /dev/null and b/" + id + "-att-x.png differ\n"} {
		if !strings.Contains(got.stdout, part) {
			t.Errorf("diff = %q, want %q", got.stdout, part)
		}
	}

	info := docstore.CheckoutInfo{Store: hostedStore("acme"), ID: "abc", New: true}
	withStub(t, stub{diff: docstore.Diff{CheckoutInfo: info, Staged: true}}).
		want("", "staged: the next checkin commits the staged metadata; kb meta get abc shows the values\n", "diff", "/p")
}

// interrupted is a checkout whose rebase was cut short: the head changed its
// body, its name, and its status, which the checkout has staged another value of.
func (l *library) interrupted() (path, id string) {
	l.t.Helper()
	if os.Getuid() == 0 {
		l.t.Skip("needs a directory mode that stops a write")
	}
	id = l.add("acme:doc", lines, docstore.FieldValue{Field: "status", Value: "draft"})
	path = l.path("checkout", "acme:doc")
	dir := filepath.Dir(path)
	l.set(id, "status", "accepted")
	removeFile(l.machine, l.dirs["acme"], id+"-doc.md")
	commitFile(l.machine, l.dirs["acme"], id+"-renamed.md", strings.Replace(lines, "one", "theirs", 1))
	l.setRow("acme", id, `"draft"`, `"superseded"`)
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // A directory needs its execute bit.
		l.t.Fatal(err)
	}
	got := l.run("checkin", path)
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // As above.
		l.t.Fatal(err)
	}
	if got.exit != 78 || got.stdout != path+"\n" || strings.Contains(got.stderr, "rebased:") {
		l.t.Fatalf("checkin = %+v, want one that died in its rebase", got)
	}
	has(l.t, got, "AGENT_ROOT_UNWRITABLE", "Kept: checkout, staged row, lock")
	return path, id
}

func TestInterruptedRebaseIsReported(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		run func(l *library, path, id string) result
		// stdout is what the command prints, or "" when it fails.
		stdout, code string
		exit         int
	}{
		"diff": {run: func(l *library, path, _ string) result { return l.run("diff", path) }},
		"diff that fails": {
			run: func(l *library, path, _ string) result {
				write(l.t, filepath.Join(filepath.Dir(path), "stray.txt"), "")
				return l.run("diff", path)
			}, code: "INVALID_FILENAME", exit: 2,
		},
		"attach": {
			run:    func(l *library, path, _ string) result { return l.run("attach", path, "x.png") },
			stdout: "![x.png](ID-att-x.png)\n",
		},
		"attach that fails": {
			run: func(l *library, path, id string) result {
				write(l.t, filepath.Join(filepath.Dir(path), id+"-att-x.png"), "held")
				return l.run("attach", path, "x.png")
			}, code: "NAME_TAKEN", exit: 5,
		},
		"checkin": {
			run:    func(l *library, path, _ string) result { return l.run("checkin", path) },
			stdout: "PATH\n", code: "REBASED", exit: 5,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLibrary(t, "acme")
			write(t, filepath.Join(l.home, "x.png"), "x")
			path, id := l.interrupted()
			got := test.run(l, path, id)
			renamed := filepath.Join(filepath.Dir(path), id+"-renamed.md")
			stdout := strings.NewReplacer("ID", id, "PATH", renamed).Replace(test.stdout)
			if got.stdout != stdout || got.exit != test.exit {
				t.Errorf("got %+v, want stdout %q and exit %d", got, stdout, test.exit)
			}
			if !strings.HasPrefix(got.stderr, "rebased: clean\nrebased: the checkout now holds the head's changes too\n"+
				"rebased: the document was renamed at the head, and its file is now "+renamed+"\n") {
				t.Errorf("stderr = %q", got.stderr)
			}
			if test.code != "" {
				has(t, got, " "+test.code+"\n")
			}
			if name == "checkin" {
				has(t, got, `Status: head "superseded", staged "accepted"`)
			} else {
				has(t, got, `status (head "superseded", staged "accepted")`+"\n", "To review the metadata, run kb meta get acme:renamed\n")
			}
			if named := strings.Count(got.stderr, "kb diff "+renamed); (named == 1) != (name != "diff") {
				t.Errorf("stderr names kb diff %d times, want once except from a diff that was printed: %q", named, got.stderr)
			}
			hasNot(t, l.run("diff", path), "rebased:")
		})
	}
}

func TestCheckinNameTaken(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	taken := l.path("create", "acme:taken")
	id, _, _ := strings.Cut(filepath.Base(taken), "-")
	l.add("acme:taken", "# First\n")
	has(t, l.refused(taken, "NAME_TAKEN", 5), "run kb get acme:taken", "kb discard "+filepath.Dir(taken), id+"-<new name>.md", "Kept: checkout, lock")
	if err := os.Rename(taken, filepath.Join(filepath.Dir(taken), id+"-other.md")); err != nil {
		t.Fatal(err)
	}
	if got := l.run("checkin", taken); got.stdout != "acme:other\n" || got.exit != 0 {
		t.Errorf("checkin = %+v", got)
	}
	l.want(id+"\n", "", "meta", "get", "acme:other", "id")
}

func TestFencedCheckout(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines)
	path := l.path("checkout", "acme:doc")
	write(t, path, "mine")
	must(l.docs.ForceRelease(context.Background(), docstore.Input{Text: id}))(t)
	has(t, l.refused(path, "FENCED", 5), "Run kb get acme:doc first", "Kept: checkout\n")
	if read(t, path) != "mine" {
		t.Error("the fenced copy changed")
	}
	got := l.run("discard", path)
	if got.stdout != "acme:doc\n" || got.exit != 0 {
		t.Errorf("discard = %+v", got)
	}
	has(t, got, "so it was not released\n")
}

func TestReadOnlyCheckin(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:edited", lines)
	l.add("acme:idle", lines)
	path, idle := l.path("checkout", "acme:edited"), l.path("checkout", "acme:idle")
	write(t, path, "mine")
	l.setPolicy("readonly")
	refused := l.refused(path, "READONLY", 4)
	has(t, refused, "keep any checkout")
	hasNot(t, refused, "kb discard")
	l.fails("READONLY", 4, "create", "acme:x")
	if got := l.run("checkin", idle); got.stdout != "acme:idle\n" || got.exit != 0 {
		t.Errorf("an unchanged checkin = %+v", got)
	}
	l.run("config", "set", "stores.acme.readonly", "true")
	has(t, l.fails("READONLY", 4, "attach", path, path), "kb config set stores.acme.readonly false")
}

func TestCheckinRefusals(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		// spoil makes the checkin of the document id at path one to refuse.
		spoil func(t *testing.T, l *library, path, id string)
		code  string
		exit  int
		fix   string
	}{
		"stray file": {
			func(t *testing.T, _ *library, path, _ string) {
				write(t, filepath.Join(filepath.Dir(path), "stray.png"), "")
			},
			"INVALID_FILENAME", 2, "rename the file",
		},
		"no document file": {
			func(t *testing.T, _ *library, path, _ string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			},
			"DOCUMENT_MISSING", 2, "-doc.md, or run kb discard ",
		},
		"emptied": {
			func(t *testing.T, _ *library, path, _ string) { write(t, path, "") },
			"DOCUMENT_EMPTY", 2, "kb delete acme:doc --force",
		},
		"deleted at the head": {
			func(t *testing.T, l *library, path, id string) {
				write(t, path, "mine")
				removeFile(l.machine, l.dirs["acme"], id+"-doc.md")
			},
			"DELETED_AT_HEAD", 5, "kb discard <path>",
		},
		"schema changed": {
			func(_ *testing.T, l *library, _, id string) {
				l.set(id, "status", "accepted")
				source := l.run("store", "config", "get", "acme").stdout
				commitFile(l.machine, l.dirs["acme"], docformat.ConfigFile, strings.Replace(source, `"accepted"`, `"approved"`, 1))
			},
			"SCHEMA_INVALID", 5, "kb meta set acme:doc <field> <value>",
		},
		"over the size cap": {
			func(t *testing.T, l *library, path, id string) {
				source := l.run("store", "config", "get", "acme").stdout
				commitFile(l.machine, l.dirs["acme"], docformat.ConfigFile, source+"\nsize_cap: \"1KiB\"\n")
				big := filepath.Join(filepath.Dir(path), id+"-att-big.png")
				write(t, big, strings.Repeat("x", 2000))
				l.fails("TOO_LARGE", 2, "attach", path, big)
			},
			"TOO_LARGE", 2, "make the file smaller",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLibrary(t, "acme")
			id := l.add("acme:doc", lines, docstore.FieldValue{Field: "status", Value: "draft"})
			path := l.path("checkout", id)
			test.spoil(t, l, path, id)
			got := l.refused(path, test.code, test.exit)
			has(t, got, test.fix)
			if kept := strings.Contains(got.stderr, "Kept:"); kept != (test.exit != 2) {
				t.Errorf("stderr = %q, want a kept detail except on a usage error", got.stderr)
			}
		})
	}
}

func TestAliasOfACheckout(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	must(l.docs.InitLocal(context.Background(), docstore.NewLocalStore{Name: "acme", Alias: "work"}))(t)
	l.add("work:doc", lines)
	for _, command := range []string{"checkin", "discard"} {
		path := l.path("checkout", "work:doc")
		write(t, path, command)
		got := l.run(command, path)
		if got.stdout != "work:doc\n" || got.exit != 0 || strings.Count(got.stderr, "aliased: work ") != 1 {
			t.Errorf("%s = %+v, want one aliased notice", command, got)
		}
	}
}

func TestDiscardDropsStaged(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", lines)
	path := l.path("checkout", "acme:doc")
	l.set(id, "summary", "short")
	l.want("acme:doc\n", "removed: checkout of acme:doc\nremoved: staged metadata summary\n", "discard", path)

	info := docstore.CheckoutInfo{Store: hostedStore("acme"), ID: "abc"}
	withStub(t, stub{discarded: docstore.Discarded{CheckoutInfo: info, Lock: docstore.LockNone, DroppedStaged: true}}).
		want("abc\n", "removed: checkout of abc\nremoved: staged metadata\n", "discard", "/p")
	withStub(t, stub{discarded: docstore.Discarded{CheckoutInfo: info, Lock: docstore.LockSkipped}}).
		want("abc\n", "removed: checkout of abc\nremoved: the lock was no longer the checkout's own, so it was not released\n", "discard", "/p")

	err := fault.CodeUpstreamError.New("the host is down", "run the command again").WithDetails([2]string{"kept", "checkout, lock"})
	has(t, withStub(t, stub{err: err}).fails("UPSTREAM_ERROR", 75, "discard", "/p"), "Kept: checkout, lock")
}

// Outcomes that need a race or a host.
func TestCheckinOutcomes(t *testing.T) {
	t.Parallel()
	const path = "/copy/abc-doc.md"
	info := docstore.CheckoutInfo{Store: hostedStore("acme"), Address: must(docaddress.Parse("acme:doc"))(t), ID: "abc", Ckid: "k123", Path: path}
	kept := func(code fault.Code) *fault.Error {
		return code.New("refused", "do this").WithDetails([2]string{"kept", "checkout"})
	}
	const commit = "0123456789abcdef"
	for name, test := range map[string]struct {
		done   docstore.CheckedIn
		err    error
		stdout string
		exit   int
		has    []string
		hasNot []string
	}{
		"committed, then changed": {
			docstore.CheckedIn{CheckoutInfo: info, Commit: commit, Lock: docstore.LockReleased}, kept(fault.CodeConflict),
			path + "\n", 5, []string{"committed: 0123456\nError: ", "CONFLICT"}, []string{"unchanged:"},
		},
		"committed, then failed": {
			docstore.CheckedIn{CheckoutInfo: info, Commit: commit, Lock: docstore.LockReleased}, fault.CodeUnknown.New("disk full", "free some space"),
			"acme:doc\n", 1, []string{"committed: 0123456\nError: disk full"}, nil,
		},
		"nothing committed, but changed": {
			docstore.CheckedIn{CheckoutInfo: info, Lock: docstore.LockReleased}, kept(fault.CodeConflict),
			path + "\n", 5, []string{"CONFLICT"}, []string{"committed:", "unchanged:"},
		},
		"unchanged, lock lost": {
			docstore.CheckedIn{CheckoutInfo: info, Unchanged: true, Lock: docstore.LockSkipped}, nil,
			"acme:doc\n", 0, []string{"unchanged: nothing to commit; the checkout has ended\nunchanged: the lock was no longer the checkout's own, so it was not released\n"}, []string{"committed:"},
		},
		"unchanged, then failed": {
			docstore.CheckedIn{CheckoutInfo: info, Lock: docstore.LockReleased}, fault.CodeUnknown.New("disk full", "free some space"),
			"acme:doc\n", 1, []string{"unchanged: ", "Error: disk full"}, []string{"committed:"},
		},
		"ended by another command": {
			docstore.CheckedIn{CheckoutInfo: info}, fault.CodeNotFound.New("there is no checkout", "list them"),
			"", 3, nil, []string{"Result:", "Kept:"},
		},
		"not found at the host": {
			docstore.CheckedIn{CheckoutInfo: info}, kept(fault.CodeNotFound), path + "\n", 3, nil, nil,
		},
		"locked":    {docstore.CheckedIn{CheckoutInfo: info}, kept(gitlock.CodeLocked), path + "\n", 5, []string{"LOCKED"}, nil},
		"busy":      {docstore.CheckedIn{CheckoutInfo: info}, kept(gitlock.CodeLockBusy), path + "\n", 75, []string{"LOCK_BUSY"}, nil},
		"contended": {docstore.CheckedIn{CheckoutInfo: info}, kept(docstore.CodeContended), path + "\n", 75, []string{"CONTENDED"}, nil},
		"denied":    {docstore.CheckedIn{CheckoutInfo: info}, kept(fault.CodePermissionDenied), path + "\n", 4, []string{"PERMISSION_DENIED"}, nil},
		"rejected":  {docstore.CheckedIn{CheckoutInfo: info}, kept(fault.CodeUpstreamRejected), path + "\n", 1, []string{"UPSTREAM_REJECTED"}, nil},
		"moved": {
			docstore.CheckedIn{CheckoutInfo: info, Commit: commit, Notices: []docstore.Notice{{Store: info.Store, MovedFrom: docstore.Repo{Host: "github.com", Owner: "old", Name: "kb"}}}}, nil,
			"acme:doc\n", 0, []string{"committed: ", "moved: store acme moved from github.com/old/kb"}, nil,
		},
	} {
		got := withStub(t, stub{checkedIn: test.done, err: carried(test.err, test.done)}).run("checkin", path)
		if got.stdout != test.stdout || got.exit != test.exit {
			t.Errorf("%s: got %+v, want stdout %q and exit %d", name, got, test.stdout, test.exit)
		}
		has(t, got, test.has...)
		hasNot(t, got, test.hasNot...)
	}
}

// The details of a lock held elsewhere are what the user needs to act on it.
func TestCheckoutLocked(t *testing.T) {
	t.Parallel()
	err := gitlock.CodeLocked.New("acme:doc is locked", "report the holder to the user").
		WithDetails([2]string{"holder", "grant"}, [2]string{"host", "laptop"}, [2]string{"started", "TIME"}, [2]string{"age", "3h"})
	has(t, withStub(t, stub{err: err}).fails("LOCKED", 5, "checkout", "acme:doc"), "Holder:  grant", "Host:    laptop", "Started: TIME", "Age:     3h")
}

// Running an interrupted command again is right only when it left nothing and
// did nothing.
func TestInterruptedFix(t *testing.T) {
	t.Parallel()
	const path = "/copy/abc-doc.md"
	info := docstore.CheckoutInfo{Store: hostedStore("acme"), Address: must(docaddress.Parse("acme:doc"))(t), ID: "abc", Ckid: "k123", Path: path}
	kept := fault.CodeUnknown.New("stopped", "do this").WithDetails([2]string{"kept", "checkout"})
	const (
		rerun      = "Fix:  rerun the command to finish the interrupted operation\n"
		unreturned = "Fix:  run kb checkout; if this command left a checkout, run kb checkin <path> or kb discard <path> on it; if not, run the command again\n"
	)
	checkin := []string{"checkin", path}
	whole := []string{"create", "acme:doc", "--file", "-"}
	for name, test := range map[string]struct {
		args []string
		done docstore.CheckedIn
		// err is the stub's, which carries done when done names a checkout.
		err error
		fix string
	}{
		"kept": {
			checkin, docstore.CheckedIn{CheckoutInfo: info}, kept,
			"Fix:  run kb checkin " + path + " to finish\n",
		},
		"kept, committed": {
			checkin, docstore.CheckedIn{CheckoutInfo: info, Commit: "0123456789"}, kept,
			"Fix:  run kb checkin " + path + " to finish\n",
		},
		"kept after a rebase": {
			checkin, docstore.CheckedIn{CheckoutInfo: info, Rebase: &docstore.Rebase{}}, kept,
			"Fix:  run kb diff " + path + " to review the rebase and settle any conflict, then run kb checkin " + path + "\n",
		},
		"committed": {
			checkin, docstore.CheckedIn{CheckoutInfo: info, Commit: "0123456789", Lock: docstore.LockReleased}, context.Canceled,
			"Fix:  the edit is committed and the checkout has ended, so do not run the command again\n",
		},
		"nothing to commit": {
			checkin, docstore.CheckedIn{CheckoutInfo: info, Lock: docstore.LockReleased}, context.Canceled,
			"Fix:  the store already holds the edit and the checkout has ended, so do not run the command again\n",
		},
		"checkout never opened": {
			whole, docstore.CheckedIn{CheckoutInfo: info}, context.Canceled,
			"Fix:  run kb checkout; if " + path + " is listed, run kb checkin " + path + " or kb discard " + path + "; if it is not, run the command again\n",
		},
		"create with no result":         {whole, docstore.CheckedIn{}, context.Canceled, unreturned},
		"create to edit with no result": {[]string{"create", "acme:doc"}, docstore.CheckedIn{}, context.Canceled, unreturned},
		"checkin with no result":        {checkin, docstore.CheckedIn{}, context.Canceled, rerun},
		"discard":                       {[]string{"discard", path}, docstore.CheckedIn{}, context.Canceled, rerun},
	} {
		err := test.err
		if test.done.Ckid != "" {
			err = fault.WithResult(err, test.done)
		}
		ctx, cancel := context.WithCancelCause(context.Background())
		m := withStub(t, stub{checkedIn: test.done, err: err})
		m.stdin = "# Doc\n"
		// The signal comes once the stores are open, after any text is read.
		open := m.open
		m.open = func(o docstore.Options) (stores, error) {
			cancel(&interrupt.Error{Signal: syscall.SIGTERM})
			return open(o)
		}
		got := m.runContext(ctx, test.args...)
		if !strings.Contains(got.stderr, "INTERRUPTED") || !strings.Contains(got.stderr, test.fix) {
			t.Errorf("%s: got %+v, want INTERRUPTED with %q", name, got, test.fix)
		}
		hasNot(t, got, "Result:")
	}
}
