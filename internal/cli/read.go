package cli

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docaddress"
	"github.com/p3bot/x/doc/docformat"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"

	"github.com/p3bot/kb/internal/render"
)

// documentHelp says what a <document> argument may be.
const documentHelp = `<document> is an address, store:path; a full id; an alias; or a fragment of a
path, alone or as store:fragment. A fragment must match one document, and a
notice then gives its address.`

func refreshFlag(cmd *cobra.Command, refresh *bool) {
	cmd.Flags().BoolVar(refresh, "refresh", false, "Sync the stores read first, and fail if one cannot be synced")
}

func (a *app) newGetCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "get <document> [<attachment>]",
		Short: "Print a document, or the path of a copy of its attachment",
		Long: `Print a document exactly as committed. With the name of an attachment, copy the
attachment to a file on this machine and print the file's absolute path. The
next read replaces the copy, and changes to it are never saved.

` + documentHelp,
		Example: `  kb get acme:designs/login
  kb get login --refresh
  kb get acme:designs/login sequence.svg`,
		Args: arguments([]string{"<document>"}, "<attachment>"),
		RunE: a.run(func(ctx context.Context, args []string) (reply, error) { return a.get(ctx, args, refresh) }),
	}
	refreshFlag(cmd, &refresh)
	return cmd
}

func (a *app) get(ctx context.Context, args []string, refresh bool) (reply, error) {
	if len(args) > 1 && args[1] == "" {
		return reply{}, fault.CodeInvalidArgument.New("the attachment name is empty", "name an attachment, or leave the argument out to print the document")
	}
	r, err := a.openRefreshable(refresh, covers(args[0]))
	if err != nil {
		return reply{}, err
	}
	in := a.input(ctx, args[0])
	if len(args) > 1 {
		file, err := r.opened.GetAttachment(ctx, in, args[1])
		found, _ := resultOf(file, err)
		r.add(found.Notices)
		if err != nil {
			return r.finish(ctx, reply{}, otherTool(err))
		}
		return r.finish(ctx, reply{out: render.Value(file.Path), notices: r.document(file.Resolution, file.Live, nil)}, nil)
	}
	content, err := r.opened.Get(ctx, in)
	found, _ := resultOf(content, err)
	r.add(found.Notices)
	if err != nil {
		return r.finish(ctx, reply{}, otherTool(err))
	}
	return r.finish(ctx, reply{out: render.Raw(content.Body), notices: r.document(content.Resolution, content.Live, nil)}, nil)
}

// document returns the notices of how the input named the document, and of what
// is editing it. liveErr is why that may no longer be so, or nil.
func (r *reading) document(res docstore.Resolution, live *docstore.LiveCheckout, liveErr error) []render.Notice {
	var out []render.Notice
	if res.ByFragment {
		out = append(out, render.Noticef(render.TokenResolved, "%s", documentName(res.Address, res.Document.ID)))
		r.named = append(r.named, res.Store)
	}
	if res.New {
		out = append(out, neverCheckedIn(res.Document.ID))
	}
	if live != nil {
		n := render.Noticef(render.TokenLiveCheckout, "the document is being edited at %s, in a checkout made %s ago", live.Path, duration.Format(live.Age))
		if liveErr != nil {
			n.Message += "; whether the checkout still holds its lock is not known: " + liveErr.Error()
		}
		out = append(out, n)
	}
	return out
}

// documentName is how output names a document: by its address, or by its id when
// it has none.
func documentName(address docaddress.Address, id string) string {
	if address == (docaddress.Address{}) {
		return id
	}
	return address.String()
}

// coverage is the stores that a command reads: those that names address, or when
// there are none every store, with ownKind only those of kb's own kind.
type coverage struct {
	names   []string
	ownKind bool
}

// covers returns the store that a <document> argument names, or every store.
func covers(text string) coverage {
	if docaddress.Classify(text) != docaddress.KindAddress {
		return coverage{}
	}
	addr, err := docaddress.Parse(text)
	if err != nil {
		return coverage{}
	}
	return coverage{names: []string{addr.Store()}}
}

// input is text with the remote that orders the candidates of an ambiguous one.
// The candidates of an address are all of one store, so it needs no order.
func (a *app) input(ctx context.Context, text string) docstore.Input {
	in := docstore.Input{Text: text}
	if kind := docaddress.Classify(text); kind == docaddress.KindID || kind == docaddress.KindPath {
		in.Remote = a.remote(ctx)
	}
	return in
}

// remoteWait bounds the read of the remote, which a slow disk must not turn into
// a slow command.
const remoteWait = time.Second

// remote returns the URL of the remote of the repository that holds the working
// directory: origin, or else the first. It is "" when there is none or it cannot
// be read, since it only orders candidates.
func (a *app) remote(ctx context.Context) string {
	dir, err := a.sys.getwd()
	if err != nil {
		a.log.Debug("the working directory is unknown", "error", err)
		return ""
	}
	git, err := gitcli.New(gitcli.Options{Env: a.sys.host.GitEnv(), Trace: a.trace().Git()})
	if err != nil {
		a.log.Debug("the remote of the working directory is not read", "error", err)
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, remoteWait)
	defer cancel()
	out, err := git.Run(ctx, gitcli.Command{Dir: dir, Args: []string{"config", "--null", "--get-regexp", `^remote\..*\.url$`}})
	if err != nil {
		a.log.Debug("the working directory has no remote", "error", err)
		return ""
	}
	first := ""
	for entry := range strings.SplitSeq(string(out), "\x00") {
		key, url, _ := strings.Cut(entry, "\n")
		if key == "remote.origin.url" {
			return url
		}
		if first == "" {
			first = url
		}
	}
	return first
}

// reading is what the docstore calls of one command on documents found of the
// stores.
type reading struct {
	opened stores
	// settled returns the same stores for a read of one that a call on opened
	// has already covered, which does not try to sync it again.
	settled func() (stores, error)
	refresh bool
	// cover is the stores that a failed refresh is counted over, and whose fields a
	// listing accepts.
	cover coverage
	// found holds one notice for each store.
	found []docstore.Notice
	// named is the stores of the addresses that the command prints.
	named []docstore.Store
}

// openReading opens the stores for a command on documents that takes no --refresh.
func (a *app) openReading() (*reading, error) { return a.openRefreshable(false, coverage{}) }

// openRefreshable opens the stores for a command that reads those of cover. With
// refresh its first call syncs each of them.
func (a *app) openRefreshable(refresh bool, cover coverage) (*reading, error) {
	_, cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	var syncTTL *time.Duration
	if refresh {
		syncTTL = new(time.Duration(0))
	}
	opened, err := a.open(cfg.Settings(), syncTTL)
	if err != nil {
		return nil, err
	}
	settled := sync.OnceValues(func() (stores, error) {
		return a.open(cfg.Settings(), new(time.Duration(math.MaxInt64)))
	})
	return &reading{opened: opened, settled: settled, refresh: refresh, cover: cover}, nil
}

// add merges the notices of one docstore call, so that each fact of a store is
// told once, with its first cause.
func (r *reading) add(notices []docstore.Notice) {
	for _, n := range notices {
		i := slices.IndexFunc(r.found, func(f docstore.Notice) bool { return f.Store.Key == n.Store.Key })
		if i < 0 {
			r.found = append(r.found, n)
			continue
		}
		f := &r.found[i]
		if f.MovedFrom == (docstore.Repo{}) && n.MovedFrom != (docstore.Repo{}) {
			f.Store, f.MovedFrom = n.Store, n.MovedFrom
		}
		if f.Cause == nil && n.Cause != nil {
			f.Cause, f.LastSync, f.LeftOut = n.Cause, n.LastSync, n.LeftOut
		}
		if f.Lacks == nil {
			f.Lacks = n.Lacks
		}
	}
}

// dependOnly drops from what was found of every store but st how fresh its clone
// is, which cannot affect a result that is of st alone. That a store moved is
// still told, since its registry entry changed.
func (r *reading) dependOnly(st docstore.Store) {
	for i := range r.found {
		if n := &r.found[i]; n.Store.Key != st.Key {
			n.Cause, n.LeftOut, n.Lacks = nil, false, nil
		}
	}
}

// covered returns the registered stores of cover, each once.
func (r *reading) covered(ctx context.Context, cover coverage) ([]docstore.Store, error) {
	if len(cover.names) == 0 && cover.ownKind {
		return ownStores(ctx, r.opened)
	}
	all, err := registered(ctx, r.opened)
	if err != nil || len(cover.names) == 0 {
		return all, err
	}
	var out []docstore.Store
	for _, name := range cover.names {
		st, ok := addressed(name, all)
		if ok && !slices.ContainsFunc(out, func(o docstore.Store) bool { return o.Key == st.Key }) {
			out = append(out, st)
		}
	}
	return out, nil
}

// nameAll adds to r.named the stores of the addresses among texts.
func (r *reading) nameAll(ctx context.Context, texts []string) error {
	var names []string
	for _, text := range texts {
		names = append(names, covers(text).names...)
	}
	if len(names) == 0 {
		return nil
	}
	found, err := r.covered(ctx, coverage{names: names})
	r.named = append(r.named, found...)
	return err
}

// errNoField is the cause of a refused field name, which a stale schema may have
// refused wrongly.
var errNoField = errors.New("no such field")

// finish adds what the read found of the stores to rep, the reply of a command
// that ended with err.
//
// A refresh that did not reach the head of every store fails, and its error takes
// the place of a result and of an error that only a fresh read could settle.
func (r *reading) finish(ctx context.Context, rep reply, err error) (reply, error) {
	found := slices.Clone(r.found)
	var failed []attempt
	if r.refresh {
		for i, n := range found {
			// A store that was left out did not fail to sync, and has its own notice.
			if n.Cause != nil && !n.LeftOut {
				failed = append(failed, attempt{store: n.Store, err: n.Cause})
				found[i] = withoutStale(n)
			}
		}
	}
	notices := render.StoreNotices(found)
	if len(failed) == 0 {
		if hasCode(err, fault.CodeAmbiguous) {
			if listErr := r.nameAll(ctx, fault.Payload(err).ValidValues); listErr != nil {
				err = errors.Join(err, listErr)
			}
		}
		rep.notices = slices.Concat(rep.notices, notices, render.Aliased(r.named...))
		return rep, err
	}
	// The count is of the stores asked for, and a failed store is one of them.
	requested, listErr := r.covered(ctx, r.cover)
	failures, rolledUp := rollUpSync(len(requested), failed)
	out := reply{notices: append(notices, failures...)}
	if err != nil && !settledByRefresh(err) {
		return out, err
	}
	if listErr != nil {
		return out, listErr
	}
	fix := "narrow the command to a store that syncs, or drop --refresh to read the clone as of its last sync"
	if own := fault.Payload(rolledUp).Fix; own != "" {
		fix = own + "; or " + fix
	}
	return out, withFix(rolledUp, fix)
}

func settledByRefresh(err error) bool {
	return errors.Is(err, errNoField) || hasCode(err, fault.CodeNotFound) || hasCode(err, fault.CodeAmbiguous) ||
		hasCode(err, fault.CodeInvalidFields)
}

func hasCode(err error, code fault.Code) bool {
	return err != nil && fault.Payload(err).Code == code.String()
}

// refixed is an error with another fix.
type refixed struct {
	err     error
	payload fault.ErrorPayload
}

// withFix returns err with fix in place of its own, and all else kept.
func withFix(err error, fix string) error {
	p := *fault.Payload(withCode(err))
	p.Fix = fix
	return &refixed{err: err, payload: p}
}

func (e *refixed) Error() string         { return e.err.Error() }
func (e *refixed) Unwrap() error         { return e.err }
func (e *refixed) Code() string          { return e.payload.Code }
func (e *refixed) Fix() string           { return e.payload.Fix }
func (e *refixed) ValidValues() []string { return e.payload.ValidValues }
func (e *refixed) RetryAfter() string    { return e.payload.RetryAfter }
func (e *refixed) Details() [][2]string  { return e.payload.Details }
func (e *refixed) ExitCode() int         { return e.payload.Exit() }

// schema returns the schema of a store that the command has already read, so that
// no store is synced twice. unusable is why its config.cue gives none, when it is
// missing or not valid.
func (r *reading) schema(ctx context.Context, store string) (schema docformat.Schema, unusable, err error) {
	settled, err := r.settled()
	if err != nil {
		return nil, nil, err
	}
	file, err := settled.ReadConfig(ctx, store)
	found, _ := resultOf(file, err)
	r.add(found.Notices)
	if hasCode(err, docstore.CodeStoreConfigMissing) || hasCode(err, docstore.CodeStoreConfigInvalid) {
		return nil, err, nil
	}
	if err != nil {
		return nil, nil, err
	}
	cfg, err := docformat.DecodeConfig(file.Source)
	if err != nil {
		return nil, err, nil
	}
	return cfg.Schema, nil, nil
}

// schemaUnknown says why the schema of a store is not known. unusable has a code
// when docstore raised it.
func schemaUnknown(store string, unusable error) render.Notice {
	reason := docstore.CodeStoreConfigInvalid.String() + ": " + unusable.Error()
	if isCoded(unusable) {
		reason = render.Reason(unusable)
	}
	return render.Noticef(render.TokenIncomplete, "the schema of store %s is not known: %s", store, reason)
}
