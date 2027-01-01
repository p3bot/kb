package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/interrupt"
	"github.com/p3bot/x/clikit/mode"
	"github.com/p3bot/x/clikit/version"
	"github.com/p3bot/x/clikit/xdg"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"
	"github.com/p3bot/x/git/githost"

	"github.com/p3bot/kb/internal/render"
)

// machine is a home directory that runs of kb share.
type machine struct {
	t    *testing.T
	home string
	// cwd is the working directory of a run, which starts as home.
	cwd string
	env map[string]string
	// stdin is what a run reads from stdin.
	stdin string
	// open replaces docstore when it is set.
	open func(docstore.Options) (stores, error)
	// lookPath finds binaries, in place of exec.LookPath when it is set.
	lookPath func(string) (string, error)
	// extend adds commands to the tree.
	extend func(*app, *cobra.Command)
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	home := t.TempDir()
	return &machine{t: t, home: home, cwd: home, env: map[string]string{"HOME": home, "PATH": os.Getenv("PATH")}}
}

func (m *machine) system(stdout, stderr io.Writer) system {
	lookup := func(name string) (string, bool) { v, ok := m.env[name]; return v, ok }
	var environ []string
	for k, v := range m.env {
		environ = append(environ, k+"="+v)
	}
	open := m.open
	if open == nil {
		open = openDocstore
	}
	lookPath := m.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	return system{
		stdin:  strings.NewReader(m.stdin),
		stdout: stdout,
		stderr: stderr,
		mode:   mode.Env{LookupEnv: lookup},
		dirs: xdg.Env{
			Getenv:  func(name string) string { return m.env[name] },
			HomeDir: func() (string, error) { return m.home, nil },
		},
		host:       githost.Env{Environ: environ, LookPath: lookPath},
		hostname:   func() (string, error) { return "test", nil },
		getwd:      func() (string, error) { return m.cwd, nil },
		version:    version.Info{Version: "v1.2.3"},
		openStores: open,
	}
}

type result struct {
	stdout, stderr string
	exit           int
}

func (m *machine) run(args ...string) result {
	m.t.Helper()
	return m.runContext(context.Background(), args...)
}

func (m *machine) runContext(ctx context.Context, args ...string) result {
	m.t.Helper()
	var stdout, stderr bytes.Buffer
	a := newApp(m.system(&stdout, &stderr))
	root := a.newRoot()
	if m.extend != nil {
		m.extend(a, root)
	}
	err := a.execute(ctx, root, args)
	if err != nil && !fault.IsPrinted(err) {
		m.t.Errorf("%v: error %v is not marked printed, so main would print it again", args, err)
	}
	return result{stdout.String(), stderr.String(), fault.ExitCode(err)}
}

// want runs kb and checks its stdout, its whole stderr, and that it succeeded.
func (m *machine) want(stdout, stderr string, args ...string) {
	m.t.Helper()
	if got := m.run(args...); got != (result{stdout, stderr, 0}) {
		m.t.Errorf("kb %s\n got %+v\nwant %+v", strings.Join(args, " "), got, result{stdout, stderr, 0})
	}
}

// fails is failsNoted for a failure that prints no notices.
func (m *machine) fails(code string, exit int, args ...string) result {
	m.t.Helper()
	got := m.failsNoted(code, exit, args...)
	if !strings.HasPrefix(got.stderr, "Error: ") {
		m.t.Errorf("kb %s: stderr %q starts with a notice", strings.Join(args, " "), got.stderr)
	}
	return got
}

// failsNoted runs kb and checks the code, the exit, an empty stdout, and that the
// error block, after any notices, has a message and a fix.
func (m *machine) failsNoted(code string, exit int, args ...string) result {
	m.t.Helper()
	got := m.run(args...)
	if got.stdout != "" || got.exit != exit || !strings.Contains(got.stderr, "  Code:") || !strings.Contains(got.stderr, " "+code+"\n") {
		m.t.Errorf("kb %s = %+v, want only a %s block and exit %d", strings.Join(args, " "), got, code, exit)
	}
	_, block, ok := strings.Cut("\n"+got.stderr, "\nError: ")
	if !ok || strings.HasPrefix(block, "\n") || !strings.Contains(block, "  Fix:") {
		m.t.Errorf("kb %s: stderr %q has no message or no fix", strings.Join(args, " "), got.stderr)
	}
	if strings.Count(got.stderr, "Error: ") != 1 {
		m.t.Errorf("kb %s printed its error more than once: %q", strings.Join(args, " "), got.stderr)
	}
	return got
}

func (m *machine) configPath() string { return filepath.Join(m.home, ".config", "kb", "config.cue") }

func (m *machine) writeConfig(text string) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(m.configPath()), 0o700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(m.configPath(), []byte(text), 0o600); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) config() string {
	m.t.Helper()
	text, err := os.ReadFile(m.configPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.t.Fatal(err)
	}
	return string(text)
}

func (m *machine) docstore() *docstore.Stores { return m.docstoreAt(time.Now) }

func (m *machine) docstoreAt(now func() time.Time) *docstore.Stores {
	m.t.Helper()
	return m.docstoreOf(documentKind(), now)
}

// docstoreOf is the stores of this machine as the tool for a kind has them.
func (m *machine) docstoreOf(kind docstore.Kind, now func() time.Time) *docstore.Stores {
	m.t.Helper()
	sys := m.system(nil, nil)
	layout, err := newApp(sys).layout()
	if err != nil {
		m.t.Fatal(err)
	}
	s, err := docstore.New(docstore.Options{
		Layout: layout, Kind: kind, Git: sys.host.GitEnv(), Host: "test", Now: now,
		Settings: docstore.Settings{Identity: gitcli.Identity{Name: "Test", Email: "test@example.com"}},
	})
	if err != nil {
		m.t.Fatal(err)
	}
	return s
}

// store registers a local store named acme.
func (m *machine) store(alias string) {
	m.t.Helper()
	if _, err := m.docstore().InitLocal(context.Background(), docstore.NewLocalStore{Name: "acme", Alias: alias}); err != nil {
		m.t.Fatal(err)
	}
}

func TestVersion(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, args := range [][]string{
		{"--version"}, {"-v"}, {"config", "set", "--version"},
		{"help", "--version"}, {"--version", "help"}, {"help", "config", "-v"},
	} {
		m.want("kb version v1.2.3\n", "", args...)
	}
}

func TestHelp(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, args := range [][]string{{}, {"--help"}, {"-h"}, {"config"}, {"help", "config", "set"}, {"config", "get", "--help"}} {
		got := m.run(args...)
		if got.exit != 0 || got.stderr != "" || !strings.Contains(got.stdout, "Usage:") {
			t.Errorf("kb %v = %+v, want help on stdout", args, got)
		}
	}
	if help := m.run("--help").stdout; strings.Contains(help, "completion") {
		t.Errorf("help offers Cobra's completion command:\n%s", help)
	}
}

func TestHelpSections(t *testing.T) {
	t.Parallel()
	for _, cmd := range tree(t).Commands() {
		if cmd.GroupID == "" {
			t.Errorf("%s is in no section of the help", cmd.CommandPath())
		}
	}
	help := newMachine(t).run("--help").stdout
	if strings.Contains(help, "Additional Commands") {
		t.Errorf("a command is outside the sections:\n%s", help)
	}
	rest := help
	for _, want := range []string{
		"\nFind and read:\n  list ", "\nEdit:\n  create ", "\n  checkin ", "\nOrganise:\n  meta ",
		"\nStores:\n  store ", "\nSetup and help:\n  doctor ", "\n  help ",
	} {
		_, after, ok := strings.Cut(rest, want)
		if !ok {
			t.Fatalf("help has no %q in its place:\n%s", want, help)
		}
		rest = after
	}
}

func TestUsageErrors(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, args := range [][]string{
		{"nosuch"}, {"--nosuch"}, {"--json"}, {"config", "nosuch"}, {"completion", "bash"}, {"help", "nosuch"}, {"help", "config", "nosuch"},
		{"config", "get", "sync-ttl", "extra"}, {"config", "set", "author.name", "Two", "Words"}, {"--debug=maybe"},
	} {
		m.fails("INVALID_ARGUMENT", 2, args...)
	}
	for _, args := range [][]string{{"config", "set"}, {"config", "set", "sync-ttl"}, {"config", "unset"}} {
		m.fails("INPUT_REQUIRED", 2, args...)
	}
}

func TestValueWithADash(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	const hint = "put -- before a value"
	for _, value := range []string{"-G", "--nick"} {
		if got := m.fails("INVALID_ARGUMENT", 2, "config", "set", "author.name", value); !strings.Contains(got.stderr, hint) {
			t.Errorf("stderr %q does not explain --", got.stderr)
		}
	}
	if got := m.fails("INVALID_ARGUMENT", 2, "--nosuch"); strings.Contains(got.stderr, hint) {
		t.Errorf("stderr %q explains -- for a command that takes no values", got.stderr)
	}
	m.want("-G\n", "settings: author.name had no value\n", "config", "set", "author.name", "--", "-G")
}

func TestRequiredFlag(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.extend = func(a *app, root *cobra.Command) {
		cmd := &cobra.Command{Use: "probe", RunE: a.run(func(context.Context, []string) (reply, error) { return reply{}, nil })}
		cmd.Flags().Bool("force", false, "")
		if err := cmd.MarkFlagRequired("force"); err != nil {
			t.Fatal(err)
		}
		root.AddCommand(cmd)
	}
	if got := m.fails("INPUT_REQUIRED", 2, "probe"); !strings.Contains(got.stderr, "--force") {
		t.Errorf("stderr %q does not name the flag", got.stderr)
	}
	m.want("", "", "probe", "--force")
}

func withProbe(t *testing.T, r reply, err error) *machine {
	t.Helper()
	m := newMachine(t)
	m.extend = func(a *app, root *cobra.Command) {
		root.AddCommand(&cobra.Command{Use: "probe", RunE: a.run(func(context.Context, []string) (reply, error) { return r, err })})
	}
	return m
}

func TestReplyOrder(t *testing.T) {
	t.Parallel()
	st := docstore.Store{Name: "acme", AddressName: "acme"}
	found := []docstore.Notice{{Store: st, Cause: errors.New("offline")}}
	coded := docstore.CodeNameTaken.New("the name is taken", "choose another")
	r := reply{out: render.Value("/tmp/x.md"), notices: render.StoreNotices(found), hints: []string{"Showing 1-1 of 2 (--next t)"}}

	// docstore's own result on the error is a type that cannot be rendered.
	m := withProbe(t, r, fault.WithResult(coded, docstore.Written{Notices: found}))
	got := m.run("probe")
	want := result{
		stdout: "/tmp/x.md\n",
		stderr: "stale_clone: store acme was read from its clone, never synced: offline\n" +
			"Showing 1-1 of 2 (--next t)\n" +
			"Error: the name is taken\n  Code: NAME_TAKEN\n  Fix:  choose another\n",
		exit: 5,
	}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	// One stream shows that stdout comes first.
	var both bytes.Buffer
	a := newApp(m.system(&both, &both))
	root := a.newRoot()
	m.extend(a, root)
	if err := a.execute(context.Background(), root, []string{"probe"}); err == nil {
		t.Error("the command's error was lost")
	}
	if both.String() != want.stdout+want.stderr {
		t.Errorf("combined output = %q", both.String())
	}
}

// A command that ignores the result on docstore's error must not hide that the
// operation took effect.
func TestIgnoredResultIsReported(t *testing.T) {
	t.Parallel()
	err := fault.WithResult(docstore.CodeNameTaken.New("the name is taken", "choose another"), docstore.Written{})
	got := withProbe(t, reply{}, err).fails("NAME_TAKEN", 5, "probe")
	if !strings.Contains(got.stderr, "  Result:") || !strings.Contains(got.stderr, "docstore.Written") {
		t.Errorf("stderr %q does not say that a result was not shown", got.stderr)
	}
}

func TestUncodedError(t *testing.T) {
	t.Parallel()
	withProbe(t, reply{}, errors.New("read registry: input/output error")).fails("UNKNOWN", 1, "probe")
}

func TestInterrupted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&interrupt.Error{Signal: syscall.SIGINT})
	got := withProbe(t, reply{}, context.Canceled).runContext(ctx, "probe")
	if got.stdout != "" || !strings.Contains(got.stderr, "INTERRUPTED") {
		t.Errorf("got %+v, want an INTERRUPTED block", got)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestLostOutputFails(t *testing.T) {
	t.Parallel()
	m := withProbe(t, reply{out: render.Value("x")}, nil)
	for _, args := range [][]string{{"probe"}, {"--help"}, {"--version"}} {
		var stderr bytes.Buffer
		a := newApp(m.system(brokenWriter{}, &stderr))
		root := a.newRoot()
		m.extend(a, root)
		err := a.execute(context.Background(), root, args)
		if fault.ExitCode(err) != 1 || !strings.Contains(stderr.String(), "no space left on device") {
			t.Errorf("kb %v: error = %v, stderr %q", args, err, stderr.String())
		}
	}
}

func TestDebug(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for _, on := range []string{"flag", "variable"} {
		args := []string{"config", "unset", "author.name"}
		if on == "flag" {
			args = append(args, "--debug")
		} else {
			m.env["KB_DEBUG"] = "1"
		}
		got := m.run(args...)
		if got.stdout != "\n" || !strings.Contains(got.stderr, `msg="git config"`) || !strings.Contains(got.stderr, "duration=") {
			t.Errorf("by %s: got %+v, want each git run with its timing", on, got)
		}
	}
	// The flag beats the variable, which is then not read.
	for _, value := range []string{"1", "maybe"} {
		m.env["KB_DEBUG"] = value
		m.want("\n", "settings: author.name had no value\n", "config", "unset", "author.name", "--debug=false")
		m.want("\n", "settings: author.name had no value\n", "--debug=false", "config", "unset", "author.name")
	}
	m.fails("CONFIG_INVALID", 78, "config", "get")
}

func TestTraceOfARequest(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.open = func(opts docstore.Options) (stores, error) {
		opts.Trace(githost.Event{Name: "github transact", Duration: 1500 * time.Millisecond})
		return openDocstore(opts)
	}
	got := m.run("config", "get", "stores.acme.readonly", "--debug")
	if !strings.Contains(got.stderr, `msg="github transact" duration=1.5s`) {
		t.Errorf("stderr = %q, want the host request", got.stderr)
	}
}
