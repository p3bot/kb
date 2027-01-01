// Package cli is kb's command tree. It parses arguments, calls docstore and the
// config, and prints their results, notices, and errors.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/interrupt"
	"github.com/p3bot/x/clikit/mode"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/clikit/version"
	"github.com/p3bot/x/clikit/xdg"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/githost"

	"github.com/p3bot/kb/internal/render"
)

// system is the process state a run reads, captured once so that a test can
// supply its own.
type system struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	mode   mode.Env
	dirs   xdg.Env
	// host is also where the environment of every git run comes from.
	host       githost.Env
	hostname   func() (string, error)
	getwd      func() (string, error)
	pid        int
	version    version.Info
	openStores func(docstore.Options) (stores, error)
}

// stores is the operations of docstore.Stores that kb's commands use.
type stores interface {
	InitLocal(ctx context.Context, n docstore.NewLocalStore) (docstore.CreatedStore, error)
	InitHosted(ctx context.Context, n docstore.NewHostedStore) (docstore.CreatedStore, error)
	Register(ctx context.Context, address string, aliases map[string]string) (docstore.Registration, error)
	ListStores(ctx context.Context) ([]docstore.StoreStatus, error)
	Details(ctx context.Context, store string) (docstore.StoreDetails, error)
	ReadConfig(ctx context.Context, store string) (docstore.ConfigFile, error)
	SetAlias(ctx context.Context, store, alias string) (docstore.Store, error)
	ClearAlias(ctx context.Context, store string) (docstore.Store, error)
	Forget(ctx context.Context, store string) (docstore.ForgottenStore, error)
	ReplaceClone(ctx context.Context, store string) (docstore.ReplacedClone, error)
	ReadSettings(ctx context.Context, store string) (docstore.StoreSettings, error)
	ChangeSettings(ctx context.Context, store string, change func(*docstore.StoreSettings)) (docstore.ChangedSettings, error)
	Sync(ctx context.Context, stores ...string) (docstore.Synced, error)
	Reindex(ctx context.Context, stores ...string) ([]docstore.ReindexOutcome, error)
	Get(ctx context.Context, in docstore.Input) (docstore.Content, error)
	GetAttachment(ctx context.Context, in docstore.Input, name string) (docstore.AttachmentCopy, error)
	List(ctx context.Context, req docstore.ListRequest) (docstore.Page[docstore.Entry], error)
	Search(ctx context.Context, req docstore.SearchRequest) (docstore.Page[docstore.Document], error)
	MetaGet(ctx context.Context, in docstore.Input) (docstore.Metadata, error)
	Create(ctx context.Context, address string, meta ...docstore.FieldValue) (docstore.Checkout, error)
	CreateWithBody(ctx context.Context, address string, body []byte, meta ...docstore.FieldValue) (docstore.CheckedIn, error)
	Checkout(ctx context.Context, in docstore.Input) (docstore.Checkout, error)
	CheckoutConfig(ctx context.Context, store string) (docstore.Checkout, error)
	ListCheckouts(ctx context.Context) ([]docstore.CheckoutStatus, error)
	Checkin(ctx context.Context, path string) (docstore.CheckedIn, error)
	Discard(ctx context.Context, path string) (docstore.Discarded, error)
	Diff(ctx context.Context, path string) (docstore.Diff, error)
	Attach(ctx context.Context, path, source, name string) (docstore.Attached, error)
	Move(ctx context.Context, in docstore.Input, to string, place *docstore.Place) (docstore.Moved, error)
	Delete(ctx context.Context, in docstore.Input) (docstore.Deleted, error)
	MetaSet(ctx context.Context, in docstore.Input, field, value string) (docstore.Written, error)
	MetaUnset(ctx context.Context, in docstore.Input, field string) (docstore.Written, error)
	MetaAdd(ctx context.Context, in docstore.Input, field string, values ...string) (docstore.Written, error)
	MetaRemove(ctx context.Context, in docstore.Input, field string, values ...string) (docstore.Written, error)
	Order(ctx context.Context, in docstore.Input, p docstore.Place) (docstore.Written, error)
	ListLocks(ctx context.Context, store string) (docstore.LockList, error)
	GetLock(ctx context.Context, in docstore.Input) (docstore.LockState, error)
	ForceRelease(ctx context.Context, in docstore.Input) (docstore.ReleasedLock, error)
	Doctor(ctx context.Context) (docstore.Health, error)
}

func openDocstore(opts docstore.Options) (stores, error) { return docstore.New(opts) }

func processSystem() system {
	return system{
		stdin:      os.Stdin,
		stdout:     os.Stdout,
		stderr:     os.Stderr,
		mode:       mode.ProcessEnv(),
		dirs:       xdg.ProcessEnv(),
		host:       githost.ProcessEnv(),
		hostname:   os.Hostname,
		getwd:      os.Getwd,
		pid:        os.Getpid(),
		version:    version.Resolve(""),
		openStores: openDocstore,
	}
}

// app is the state of one run.
type app struct {
	sys    system
	stdout *stickyWriter
	out    *output.Output
	log    *slog.Logger
	debug  bool
	// started reports that a command's own code ran, so that an error before
	// it is one of the command line.
	started bool
	reply   reply
}

// reply is what a command prints. A command that fails after it took effect
// returns one with its error.
type reply struct {
	// out goes to stdout. Nil prints nothing.
	out output.TextRenderer
	// notices follow on stderr, then each of hints that is not empty.
	notices []render.Notice
	hints   []string
	// interrupted, when not empty, is the fix of an error that an interrupt
	// caused. It is for a command that knows what it left behind.
	interrupted string
}

func newApp(sys system) *app {
	stdout := &stickyWriter{w: sys.stdout}
	return &app{
		sys:    sys,
		stdout: stdout,
		// kb writes no ANSI and has no output modes, so it never detects them.
		out: output.New(stdout, sys.stderr, mode.Modes{}),
		log: slog.New(slog.DiscardHandler),
	}
}

// Execute runs kb with the process's arguments. Every error it returns has been
// printed, and carries its exit code.
func Execute(ctx context.Context) error {
	a := newApp(processSystem())
	return a.execute(ctx, a.newRoot(), os.Args[1:])
}

// execute runs root and prints the reply, its notices, and then the error.
func (a *app) execute(ctx context.Context, root *cobra.Command, args []string) error {
	root.SetArgs(args)
	root.SetOut(a.stdout)
	root.SetErr(a.sys.stderr)
	cmd, err := root.ExecuteContextC(ctx)
	if a.stdout.err != nil && errors.Is(err, a.stdout.err) {
		// Cobra returns a failed write of the version, which is reported below.
		err = nil
	}
	if err != nil && !a.started && !isCoded(err) {
		err = fault.CodeInvalidArgument.New(err.Error(), parseFix(cmd, err)).WithCause(err)
	}

	writeErr := a.out.Data(a.reply.out)
	if a.stdout.err != nil {
		writeErr = a.stdout.err
	}
	if writeErr != nil {
		err = errors.Join(err, fault.CodeUnknown.New(fmt.Sprintf("cannot write to stdout: %v", writeErr),
			"check where stdout goes; the command itself may have taken effect").WithCause(writeErr))
	}
	for _, n := range a.reply.notices {
		a.out.Notice(n.String())
	}
	for _, hint := range a.reply.hints {
		if hint != "" {
			a.out.Notice(hint)
		}
	}
	if err == nil {
		return nil
	}

	err = interrupt.Outcome(ctx, withCode(err))
	if _, interrupted := errors.AsType[*interrupt.Error](err); interrupted && a.reply.interrupted != "" {
		err = withFix(err, a.reply.interrupted)
	}
	a.log.Debug("command failed", "command", cmd.CommandPath(), "code", fault.Payload(err).Code)
	if a.reply.out != nil || len(a.reply.notices) > 0 {
		// The reply holds what docstore's own result on the error says. Without
		// a reply that result stays, so that out reports it as not shown.
		err = fault.WithResult(err, nil)
	}
	return a.out.Err(err)
}

// parseFix returns the fix of an error the parser raised for cmd.
func parseFix(cmd *cobra.Command, err error) string {
	help := "run " + cmd.CommandPath() + " --help"
	if _, ok := errors.AsType[*pflag.NotExistError](err); ok && !cmd.HasSubCommands() {
		return "put -- before a value that starts with a dash, or " + help
	}
	return help
}

// withCode returns err, as UNKNOWN when it has no code.
func withCode(err error) error {
	if isCoded(err) {
		return err
	}
	return fault.CodeUnknown.New(err.Error(), "run the command again with --debug to see what it did").WithCause(err)
}

// resultOf returns what an operation that returned v and err did: v when it
// succeeded, or the result that its error carries. It reports false when it did
// nothing.
func resultOf[T any](v T, err error) (T, bool) {
	if err == nil {
		return v, true
	}
	carried, _, _ := fault.Result(err)
	result, ok := carried.(T)
	return result, ok
}

func isCoded(err error) bool {
	var coded fault.Coder
	return errors.As(err, &coded)
}

// stickyWriter keeps the first write error, since Cobra writes help and the
// version without checking.
type stickyWriter struct {
	w   io.Writer
	err error
}

func (s *stickyWriter) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.w.Write(p)
	s.err = err
	return n, err
}
