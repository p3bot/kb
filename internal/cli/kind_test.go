package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
)

func scriptKind() docstore.Kind {
	return docstore.Kind{StoreKind: docformat.StoreKind{Name: "script", Syntax: docformat.SyntaxPlain}}
}

// addTo commits a document of another kind and returns its id.
func addTo(t *testing.T, tool *docstore.Stores, address, body string) string {
	t.Helper()
	return must(tool.CreateWithBody(context.Background(), address, []byte(body)))(t).ID
}

func TestDocumentOfAnotherKind(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	tk, oi := l.other("p3tk", ticketKind()), l.other("p3scr", scriptKind())
	ticket, script := addTo(t, tk, "p3tk:login", "# Login\n"), addTo(t, oi, "p3scr:build", "echo\n")
	must(tk.AddAliases(context.Background(), docstore.Input{Text: ticket}, "old-7"))(t)
	l.stdin = "x\n"

	commands := [][]string{
		{"get", "%"}, {"get", "%", "a.png"}, {"meta", "get", "%"}, {"meta", "get", "%", "status"}, {"checkout", "%"},
		{"meta", "set", "%", "status", "draft"}, {"meta", "unset", "%", "status"}, {"meta", "add", "%", "tags", "a"}, {"meta", "remove", "%", "tags", "a"},
		{"order", "%", "--last"}, {"order", "acme:doc", "--before", "%"}, {"move", "%", "acme:x"}, {"delete", "%", "--force"},
		{"lock", "get", "%"}, {"lock", "release", "%", "--force"},
	}
	for _, command := range commands {
		for input, want := range map[string]struct{ message, fix string }{
			ticket:        {ticket + " is of kind ticket, in store p3tk, and this tool works with kind document\n", "run tk get " + ticket},
			"p3tk:login":  {ticket + " is of kind ticket, in store p3tk, and this tool works with kind document\n", "run tk get " + ticket},
			"old-7":       {ticket + " is of kind ticket, in store p3tk, and this tool works with kind document\n", "run tk get " + ticket},
			script:        {script + " is of kind script, in store p3scr, and this tool works with kind document\n", "use oi, the tool for stores of kind script"},
			"p3tk:nosuch": {"store p3tk is of kind ticket, and this tool works with kind document\n", "use tk, the tool for stores of kind ticket"},
		} {
			args := strings.Split(strings.ReplaceAll(strings.Join(command, " "), "%", input), " ")
			if command[0] == "lock" && want.fix == "run tk get "+ticket {
				want.fix = "use tk, the tool for stores of kind ticket"
			}
			has(t, l.fails("WRONG_KIND", 2, args...), "Error: "+want.message, "Fix:   "+want.fix+"\n")
		}
	}
	for _, id := range []string{ticket, script} {
		if got, want := l.fails("WRONG_KIND", 2, "list", id), l.run("get", id); got != want {
			t.Errorf("list %s = %+v, want what get prints, %+v", id, got, want)
		}
	}
	has(t, l.fails("WRONG_KIND", 2, "list", ticket), "Fix:   run tk get "+ticket+"\n")
	for _, args := range [][]string{{"list", "p3tk:"}, {"list", "p3tk:login"}, {"search", "login", "--store", "p3tk"}, {"lock", "list", "p3tk"}, {"create", "p3tk:new"}, {"create", "p3tk:new", "--file", "-"}} {
		has(t, l.fails("WRONG_KIND", 2, args...), "Error: store p3tk is of kind ticket,", "use tk, the tool for stores of kind ticket\n")
	}

	// Their own tool made these checkouts, and only it can end them.
	path := must(tk.Checkout(context.Background(), docstore.Input{Text: ticket}))(t).Path
	l.want("", "", "checkout")
	for _, args := range [][]string{{"checkin", path}, {"discard", path}, {"diff", path}, {"attach", path, path}} {
		var got result
		if args[0] == "checkin" {
			got = l.refused(path, "WRONG_KIND", 2)
		} else {
			got = l.fails("WRONG_KIND", 2, args...)
		}
		has(t, got, ticket+" is of kind ticket", "use tk, the tool for stores of kind ticket\n")
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

// The fix for several documents keeps docstore's words for each that is no ticket.
func TestAliasOfSeveralOtherKinds(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	first, second, oi := l.other("one", ticketKind()), l.other("two", ticketKind()), l.other("p3scr", scriptKind())
	a, b, c := addTo(t, first, "one:x", "# X\n"), addTo(t, second, "two:x", "# X\n"), addTo(t, oi, "p3scr:x", "echo\n")
	// Only a write made outside the tools can give one alias to several documents.
	for store, id := range map[string]string{"one": a, "two": b, "p3scr": c} {
		l.setRow(store, id, "created:", "aliases: [\"old\"]\ncreated:")
	}
	got := l.fails("WRONG_KIND", 2, "get", "old")
	has(t, got, a+" is of kind ticket, in store one", "run tk get "+a, "run tk get "+b, "for store p3scr, use oi, the tool for stores of kind script")

	opened := must(newApp(l.system(nil, nil)).openStores())(t)
	_, err := opened.Get(context.Background(), docstore.Input{Text: "old"})
	for part := range strings.SplitSeq(fault.Payload(err).Fix, "; ") {
		if strings.HasPrefix(part, "for store p3scr,") {
			has(t, got, part)
			return
		}
	}
	t.Errorf("docstore's fix %q has no part for p3scr", fault.Payload(err).Fix)
}

func TestDoctorNamesTheToolOfAnOldCheckout(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	addTo(t, l.other("p3tk", ticketKind()), "p3tk:login", "# Login\n")
	past := l.docstoreOf(ticketKind(), func() time.Time { return time.Now().Add(-48 * time.Hour) })
	must(past.Checkout(context.Background(), docstore.Input{Text: "p3tk:login"}))(t)
	fix := row(t, l.run("doctor"), "warning", "OLD_CHECKOUT", "p3tk:login")
	if !strings.Contains(fix, "tk, the tool for stores of kind ticket") || strings.Contains(fix, "kb discard") {
		t.Errorf("row %q does not send the reader to tk", fix)
	}
}

func TestOtherToolQuotesTheID(t *testing.T) {
	t.Parallel()
	wrong := &docstore.WrongKindError{Kind: "document", Found: []docstore.OtherKind{{Store: hostedStore("p3tk"), Kind: "ticket", ID: "$(x)"}}}
	err := docstore.CodeWrongKind.New(wrong.Error(), "use tk").WithCause(wrong)
	has(t, withStub(t, stub{err: err}).fails("WRONG_KIND", 2, "get", "p3tk:x"), "Fix:  run tk get '$(x)'\n")
}

func TestListsPassOverOtherKinds(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:login", "# Login\n")
	tk := l.other("p3tk", ticketKind())
	ticket := addTo(t, tk, "p3tk:login-page", "# Login page\n")
	l.want("acme:login\tLogin\n", "", "list")
	l.want("acme:login\tLogin\n", "", "list", "--tree", "--refresh")
	l.want("acme:login\tLogin\n", "", "search", "login")
	l.fails("NOT_FOUND", 3, "get", "login-pa")

	commitFile(l.machine, l.dirs["p3tk"], "config.cue", strings.Replace(l.show("p3tk", "config.cue"), "fields:", "fields: points: type: \"text\"\nfields:", 1)+"\n")
	hasNot(t, l.fails("INVALID_FIELDS", 2, "list", "--fields", "points"), "points,", "incomplete:")
	l.fails("INVALID_FIELDS", 2, "search", "login", "--fields", "points")
	hasNot(t, l.fails("INVALID_FIELDS", 2, "list", id, "--fields", "points"), "points,", "incomplete:")

	l.hold("acme", id, checkoutLock)
	l.hold("p3tk", ticket, checkoutLock)
	l.want("acme\tacme:login\n", "", "lock", "list", "--fields", "store,address")
	commitFile(l.machine, l.dirs["p3tk"], "config.cue", "junk")
	got := l.run("lock", "list", "--fields", "store,address")
	has(t, got, "lock_list_failed: p3tk: STORE_CONFIG_INVALID: ")
	if got.stdout != "acme\tacme:login\n" || got.exit == 0 {
		t.Errorf("lock list = %+v", got)
	}
}

func TestRefreshCountsItsOwnKind(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.add("acme:guide", "# Guide\n")
	elsewhere := l.add("beta:notes", "# Notes\n")
	l.other("p3tk", ticketKind())
	l.stale(stale{notice: docstore.Notice{Cause: errOffline}, failing: []string{"acme"}})
	for _, args := range [][]string{{"list", "--refresh"}, {"search", "guide", "--refresh"}} {
		has(t, l.failsNoted("UPSTREAM_ERROR", 75, args...), "Error: 1 of 2 stores not synced: acme (UPSTREAM_ERROR)")
	}
	// The store that fails need not be the one with the match.
	for _, filter := range []string{"gui", "notes"} {
		has(t, l.failsNoted("UPSTREAM_ERROR", 75, "list", filter, "--refresh"), "Error: 1 of 2 stores not synced: acme (UPSTREAM_ERROR)")
	}
	// An id can be of any kind, so its lookup reads every store.
	for _, filter := range []string{"benchmarks", elsewhere} {
		has(t, l.failsNoted("UPSTREAM_ERROR", 75, "list", filter, "--refresh"), "Error: 1 of 3 stores not synced")
	}
	has(t, l.failsNoted("UPSTREAM_ERROR", 75, "get", "guide", "--refresh"), "Error: 1 of 3 stores not synced")
}

// unsynced is docstore when the store of another kind cannot be synced, which a
// listing reads only to look up an id.
type unsynced struct{ stale }

func (u unsynced) List(ctx context.Context, req docstore.ListRequest) (docstore.Page[docstore.Entry], error) {
	if docaddress.Classify(req.Filter) != docaddress.KindID {
		return u.stores.List(ctx, req)
	}
	return u.stale.List(ctx, req)
}

func TestRefreshOfAnotherKindForAnID(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	id := l.add("acme:guide", "# Guide\n")
	l.other("p3tk", ticketKind())
	l.open = func(opts docstore.Options) (stores, error) {
		opened, err := openDocstore(opts)
		return unsynced{stale{stores: opened, notice: docstore.Notice{Cause: errOffline}, failing: []string{"p3tk"}}}, err
	}
	for _, filter := range []string{id, "benchmarks"} {
		has(t, l.failsNoted("UPSTREAM_ERROR", 75, "list", filter, "--refresh"), "Error: 1 of 2 stores not synced: p3tk (UPSTREAM_ERROR)")
	}
	for _, filter := range []string{"guide", "acme:", "acme:gui"} {
		l.want("acme:guide\tGuide\n", "", "list", filter, "--refresh")
	}
}

// A store that cannot be read leaves the others' answer, and is never told as one
// that was not synced.
func TestLeftOutStores(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme", "beta")
	l.add("acme:guide", "# Guide\n")
	l.add("beta:guide", "# Other\n")
	source := l.show("beta", "config.cue")
	const notice = "left_out: store beta could not be read, so its documents may be missing from the answer: %s: "
	for code, spoil := range map[string]func(){
		"STORE_CONFIG_INVALID": func() { commitFile(l.machine, l.dirs["beta"], "config.cue", "junk") },
		"STORE_CONFIG_MISSING": func() { removeFile(l.machine, l.dirs["beta"], "config.cue") },
		"KIND_MISMATCH": func() {
			commitFile(l.machine, l.dirs["beta"], "config.cue", strings.Replace(source, `".md"`, `".txt"`, 1)+"\n")
		},
	} {
		spoil()
		for _, refresh := range [][]string{nil, {"--refresh"}} {
			for stdout, args := range map[string][]string{
				"acme:guide\tGuide\n": {"list"}, "guide\n": {"list", "guide", "--fields", "name"}, "acme:guide\n": {"search", "guide", "--fields", "address"}, "# Guide\n": {"get", "gui"}, "\n": {"list", "--fields", "status"},
			} {
				got := l.run(append(args, refresh...)...)
				if got.stdout != stdout || got.exit != 0 || strings.Count(got.stderr, "left_out:") != 1 {
					t.Errorf("%s: kb %v %v = %+v, want %q and one notice", code, args, refresh, got, stdout)
				}
				has(t, got, fmt.Sprintf(notice, code), "; fix: ")
				hasNot(t, got, "stale_clone:", "sync_failed:", "incomplete:")
			}
		}
		for _, args := range [][]string{{"list", "--fields", "titel"}, {"search", "guide", "--fields", "titel"}} {
			got := l.failsNoted("INVALID_FIELDS", 2, args...)
			has(t, got, fmt.Sprintf(notice, code), `unknown field: "titel"`, "status, summary, tags, related\n")
			hasNot(t, got, "incomplete:")
			if strings.Count(got.stderr, "left_out:") != 1 {
				t.Errorf("%s: kb %v = %+v, want one left_out notice", code, args, got)
			}
		}
		for _, filter := range []string{"beta:", "beta", "zebra", "benchmarks"} {
			hasNot(t, l.fails(code, 78, "list", filter), "NOT_FOUND")
		}
		commitFile(l.machine, l.dirs["beta"], "config.cue", source+"\n")
	}

	if err := os.RemoveAll(l.dirs["beta"]); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"list"}, {"list", "--fields", "status"}, {"search", "guide"}} {
		got := l.run(args...)
		has(t, got, fmt.Sprintf(notice, "STORE_UNREADABLE"))
		if got.exit != 0 || got.stdout == "" {
			t.Errorf("kb %v = %+v", args, got)
		}
	}
}

func TestLinksAcrossKinds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	l := newLibrary(t, "acme")
	id := l.add("acme:doc", "# Doc\n")
	tk, oi := l.other("p3tk", ticketKind()), l.other("p3scr", scriptKind())
	ticket, script := addTo(t, tk, "p3tk:login", "# Login, sign-in\n"), addTo(t, oi, "p3scr:build", "echo\n")
	must(tk.MetaAdd(ctx, docstore.Input{Text: ticket}, "related", id))(t)

	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "related", ticket, "p3scr:build")
	l.commitsOnce("acme:doc", "meta", "remove", "acme:doc", "related", "p3scr:build")
	l.commitsOnce("acme:doc", "meta", "add", "acme:doc", "related", script)
	links := func(want string) result {
		t.Helper()
		got := l.run("meta", "get", "acme:doc")
		if _, shown, _ := strings.Cut(got.stdout, "related\t"); shown != want || got.exit != 0 {
			t.Errorf("meta get = %+v\nwant %q", got, want)
		}
		return got
	}
	incoming := "related (incoming)\tp3tk:login,ticket,Login, sign-in\n"
	outgoing := "related (outgoing)\tp3tk:login,ticket,Login, sign-in\nrelated (outgoing)\tp3scr:build,script,\n"
	links(ticket + "," + script + "\n" + outgoing + incoming)
	l.want(ticket+"\n"+script+"\n", "", "meta", "get", "acme:doc", "related")

	// A staged link is listed with the committed ones, each document once.
	other := l.add("acme:other", "# Other\n")
	path := l.path("checkout", "acme:doc")
	must(l.docs.MetaAdd(ctx, docstore.Input{Text: id}, "related", other))(t)
	all := ticket + "," + script
	links(all + "  (staged: " + all + "," + other + ")\n" + outgoing + "related (outgoing)\tacme:other,document,Other\n" + incoming)
	l.run("discard", path)

	// A document that is gone has only its id, and one that may not be has a notice.
	must(oi.Delete(ctx, docstore.Input{Text: script}))(t)
	outgoing = strings.Replace(outgoing, "p3scr:build,script,", script+",,", 1)
	hasNot(t, links(all+"\n"+outgoing+incoming), "incomplete:")
	commitFile(l.machine, l.dirs["p3scr"], "config.cue", "junk")
	has(t, links(all+"\n"+outgoing+incoming), "incomplete: whether document "+script+" exists is not known, since some store could not be read: ", "incomplete: links from some stores may be missing: ")

	got := l.run("delete", "acme:doc", "--force")
	has(t, got, "in p3tk:login (ticket \"Login, sign-in\")\n")
}

// A checkout outlives a store whose kind can no longer be read, and a refused
// checkin says that it was kept.
func TestCheckoutOfAnUnknownKind(t *testing.T) {
	t.Parallel()
	for code, tc := range map[string]struct {
		spoil func(l *library, source string)
		fix   string
	}{
		"STORE_CONFIG_INVALID": {
			func(l *library, _ string) { commitFile(l.machine, l.dirs["acme"], "config.cue", "junk") },
			"run kb store config checkout acme, correct the copy, then run kb checkin <path of the copy>",
		},
		"STORE_CONFIG_MISSING": {
			func(l *library, _ string) { removeFile(l.machine, l.dirs["acme"], "config.cue") },
			"ask the user to restore the store",
		},
		"KIND_MISMATCH": {
			func(l *library, source string) {
				commitFile(l.machine, l.dirs["acme"], "config.cue", strings.Replace(source, `".md"`, `".txt"`, 1)+"\n")
			},
			"ask the user which definition is right",
		},
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			l := newLibrary(t, "acme")
			id := l.add("acme:doc", "# Doc\n")
			path := l.path("checkout", "acme:doc")
			write(t, path, "# Mine\n")
			source := l.show("acme", "config.cue")
			tc.spoil(l, source)

			got := l.run("checkout", "--fields", "id,path")
			if got.stdout != id+"\t"+path+"\n" || got.exit != 0 {
				t.Errorf("checkout = %+v", got)
			}
			has(t, got, "incomplete: the checkout at "+path+" cannot be checked in until this is settled, and a discard works but deletes the edit: "+code+": ", tc.fix)

			has(t, l.refused(path, code, 78), "checkout, lock\n", tc.fix)
			for _, args := range [][]string{{"diff", path}, {"attach", path, path}} {
				has(t, l.fails(code, 78, args...), tc.fix)
			}

			commitFile(l.machine, l.dirs["acme"], "config.cue", source+"\n")
			l.commitsOnce("acme:doc", "checkin", path)
			l.want("# Mine\n", "", "get", id)
		})
	}
}

func TestPaths(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.run("config", "set", "sync-ttl", "1m")
	path := l.path("create", "acme:doc")
	if root := filepath.Join(l.home, ".agents", "p3bot", "docstore") + "/"; !strings.HasPrefix(path, root) {
		t.Errorf("a checkout is at %s, want it under %s", path, root)
	}
	for _, file := range []string{".config/kb/config.cue", ".local/state/kb/config.lock", ".config/docstore/registry.cue"} {
		if _, err := os.Stat(filepath.Join(l.home, file)); err != nil {
			t.Error(err)
		}
	}
	for _, file := range []string{".config/docstore/config.cue", ".local/state/docstore/config.lock", ".local/share/kb"} {
		if _, err := os.Stat(filepath.Join(l.home, file)); err == nil {
			t.Errorf("there is a %s", file)
		}
	}
	if info := must(os.Stat(path))(t); info.Mode().Perm()&0o111 != 0 {
		t.Errorf("the mode of a checkout's file is %v", info.Mode())
	}
}
