package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/p3bot/x/clikit/interrupt"
	"github.com/p3bot/x/doc/docstore"
)

const healthy = "healthy: every check ran and found nothing\n"

// row checks that kb doctor printed one row that starts with the fields given,
// and returns its problem and fix.
func row(t *testing.T, got result, fields ...string) string {
	t.Helper()
	rest, ok := strings.CutPrefix(got.stdout, strings.Join(fields, "\t")+"\t")
	if !ok || strings.Count(got.stdout, "\n") != 1 || strings.Count(rest, "\t") != 1 {
		t.Errorf("doctor = %+v, want one row that starts with %q", got, fields)
	}
	return rest
}

func TestDoctorHealthy(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	l.want("", healthy, "doctor")
	l.checkout("acme:doc")
	l.want("", healthy, "doctor")
}

func TestDoctorNoIdentity(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	got := m.run("doctor")
	if fix := row(t, got, "error", "CONFIG_INVALID", "acme"); !strings.Contains(fix, "kb config set author.name") {
		t.Errorf("row %q does not say how to set the author", fix)
	}
	if got.exit != 1 || !strings.HasPrefix(got.stderr, "Error: ") {
		t.Errorf("doctor = %+v, want exit 1 and no healthy notice", got)
	}
	has(t, got, "UNHEALTHY")
}

func TestDoctorOldCheckout(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	past := l.docstoreAt(func() time.Time { return time.Now().Add(-48 * time.Hour) })
	made := must(past.Checkout(context.Background(), docstore.Input{Text: "acme:doc"}))(t)

	got := l.run("doctor")
	rest := row(t, got, "warning", "OLD_CHECKOUT", "acme:doc")
	for _, part := range []string{made.Path, "held by Test on test", "only the user decides", "kb discard "} {
		if !strings.Contains(rest, part) {
			t.Errorf("row %q does not contain %q", rest, part)
		}
	}
	if got.exit != 0 || got.stderr != "" {
		t.Errorf("doctor = %+v, want exit 0 and nothing on stderr", got)
	}
	l.run("config", "set", "lock-age-warning", "0")
	l.want("", healthy, "doctor")
}

func TestDoctorIncompleteCheck(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	l.checkout("acme:doc")
	records, err := filepath.Glob(filepath.Join(l.home, ".local", "state", "docstore", "stores", "*", "checkouts", "*"))
	if err != nil || len(records) != 1 {
		t.Fatalf("checkout records = %q, %v", records, err)
	}
	if err := os.WriteFile(records[0], []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := l.run("doctor")
	if got.exit != 0 || !strings.Contains(got.stdout, "warning\tCHECK_INCOMPLETE\tacme\t") || got.stderr != "" {
		t.Errorf("doctor = %+v, want a CHECK_INCOMPLETE warning, exit 0, and no healthy notice", got)
	}
}

func TestDoctorPrintsResultsAsGiven(t *testing.T) {
	t.Parallel()
	check := func(level docstore.CheckLevel, code, subject string) docstore.CheckResult {
		return docstore.CheckResult{Level: level, Code: code, Subject: subject, Problem: "a\tb", Fix: "do"}
	}
	acme, other := hostedStore("acme"), hostedStore("acme")
	other.Key, other.Alias, other.AddressName = "other-key", "work", "work"
	health := docstore.Health{
		Machine: []docstore.CheckResult{check(docstore.LevelWarning, "M1", ""), check(docstore.LevelError, "M2", "")},
		Stores: []docstore.StoreHealth{
			{Store: acme, Results: []docstore.CheckResult{check(docstore.LevelWarning, "A1", "acme:x"), check(docstore.LevelError, "A2", "acme")}},
			{Store: other},
		},
	}
	got := withStub(t, stub{health: health}).run("doctor")
	want := "error\tM2\t\ta b\tdo\nerror\tA2\tacme\ta b\tdo\nwarning\tM1\t\ta b\tdo\nwarning\tA1\tacme:x\ta b\tdo\n"
	if got.stdout != want || got.exit != 1 {
		t.Errorf("doctor = %+v, want\n%s", got, want)
	}
	has(t, got, "UNHEALTHY", "2 check results are errors")
	hasNot(t, got, "aliased:", "healthy:")

	health.Machine[0].Code = docstore.CheckInterruptedMove
	has(t, withStub(t, stub{health: health}).run("doctor"), "aliased: work ")
}

// Without a home directory there is nowhere to find a store.
func TestDoctorWithoutHome(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.home = ""
	m.open = func(docstore.Options) (stores, error) {
		t.Error("doctor opened the stores")
		return stub{}, nil
	}
	got := m.run("doctor")
	first, rest, _ := strings.Cut(got.stdout, "\n")
	if got.exit != 1 || !strings.HasPrefix(first, "error\tCONFIG_INVALID\t\t") || !strings.Contains(first, "home directory") {
		t.Errorf("doctor = %+v, want the cause as an error", got)
	}
	if rest != "warning\tCHECK_INCOMPLETE\t\tno store was checked, since the settings of this machine are not known\tcorrect what the CONFIG_INVALID result names, then run kb doctor again\n" {
		t.Errorf("row %q does not say that the checks did not run", rest)
	}
	has(t, got, "UNHEALTHY")
}

func TestDoctorWithAnInvalidConfig(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	l.add("acme:doc", "# Doc\n")
	commitFile(l.machine, l.dirs["acme"], "stray.txt", "x")
	l.writeConfig("author: 3\n")
	l.env["GIT_CONFIG_GLOBAL"] = filepath.Join(l.home, ".gitconfig")
	write(t, filepath.Join(l.home, ".gitconfig"), "[user]\n\tname = Ada\n\temail = ada@example.com\n")
	got := l.run("doctor")
	rows := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if got.exit != 1 || len(rows) != 3 {
		t.Fatalf("doctor = %+v, want three rows and exit 1", got)
	}
	for i, want := range []string{"error\tCONFIG_INVALID\t\t", "warning\tCHECK_INCOMPLETE\t\tthe checks used the default settings, ", "warning\tOWNERLESS_FILE\tacme"} {
		if !strings.HasPrefix(rows[i], want) {
			t.Errorf("row %q does not start with %q", rows[i], want)
		}
	}
	if !strings.HasSuffix(rows[1], "\tcorrect "+l.configPath()+" first, then run kb doctor again") {
		t.Errorf("row %q does not say what to do first", rows[1])
	}
	has(t, got, "UNHEALTHY")
}

func TestDoctorInterrupted(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&interrupt.Error{Signal: syscall.SIGINT})
	got := l.runContext(ctx, "doctor")
	if got.stdout != "" || got.exit == 0 {
		t.Errorf("doctor = %+v, want a failure and no results", got)
	}
	has(t, got, "INTERRUPTED")
}

func TestDoctorUndeclaredField(t *testing.T) {
	t.Parallel()
	l := newLibrary(t, "acme")
	target := l.add("acme:target", "# Target\n")
	l.add("acme:doc", "# Doc\n",
		docstore.FieldValue{Field: "summary", Value: "old"}, docstore.FieldValue{Field: "tags", Value: "a"},
		docstore.FieldValue{Field: "tags", Value: "b"}, docstore.FieldValue{Field: "related", Value: target})
	l.want("", healthy, "doctor")

	path := l.path("store", "config", "checkout", "acme")
	write(t, path, documentConfig+"name: \"acme\"\nfields: status: {type: \"enum\", values: [\"draft\"]}\n")
	if got := l.run("checkin", path); got.exit != 0 {
		t.Fatalf("checkin = %+v", got)
	}

	got := l.run("doctor")
	if got.exit != 0 {
		t.Errorf("doctor = %+v, want warnings alone", got)
	}
	for _, field := range []string{"summary", "tags", "related"} {
		if !strings.Contains(got.stdout, "warning\tUNDECLARED_FIELD\tacme:doc\tthe metadata field "+field+" ") ||
			!strings.Contains(got.stdout, "\trun kb meta unset acme:doc "+field+"\n") {
			t.Errorf("doctor = %+v, want a warning for %s with the command that clears it", got, field)
		}
		l.commitsOnce("acme:doc", "meta", "unset", "acme:doc", field)
	}
	l.want("", healthy, "doctor")
}
