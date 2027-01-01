package cli

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/doc/docstore"

	"github.com/p3bot/kb/internal/render"
)

var checkFields = []string{"level", "code", "subject", "problem", "fix"}

func (a *app) newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine and its stores for problems",
		Long: `Check this machine and every registered store, of any kind, and list the
problems found as tab-separated values with no header, errors first: ` + strings.Join(checkFields, ", ") + `.

An error stops reading, editing, or saving, and the exit code is then 1. A warning
does not, and warnings alone exit 0. A check that could not run is a warning. A
healthy: notice says that every check ran and found nothing.

The subject is a document's address, a store, a store with a path or an id after a
colon, or empty for a problem of the machine.

Doctor repairs nothing. To test that the token can write, it sends each GitHub
store one object that no branch refers to, except a store that is read-only on
this machine. It does not check whether an agent is allowed to edit the files of
a checkout.`,
		Example: `  kb doctor
  kb doctor --debug`,
		Args: arguments(nil),
		RunE: a.run(a.doctor),
	}
}

func (a *app) doctor(ctx context.Context, _ []string) (reply, error) {
	health, err := a.health(ctx)
	if err != nil {
		return reply{}, err
	}
	results := health.Results()
	if len(results) == 0 {
		return reply{notices: []render.Notice{render.Noticef(render.TokenHealthy, "every check ran and found nothing")}}, nil
	}
	slices.SortStableFunc(results, func(a, b docstore.CheckResult) int { return cmp.Compare(levelRank(a), levelRank(b)) })
	selected, err := render.Fields(nil, checkFields, checkFields)
	if err != nil {
		return reply{}, err
	}
	out := output.NewTable(selected, results, func(r docstore.CheckResult) map[string]any {
		return map[string]any{"level": string(r.Level), "code": r.Code, "subject": r.Subject, "problem": r.Problem, "fix": r.Fix}
	})
	return reply{out: out, notices: render.Aliased(namedIn(health)...)}, docstore.FoldChecks(results)
}

func levelRank(r docstore.CheckResult) int {
	if r.Level == docstore.LevelError {
		return 0
	}
	return 1
}

// health is what docstore's checks found. kb's own config that cannot be loaded is
// a result too, beside what the checks find under the default settings. Without a
// home directory there are no stores to check.
func (a *app) health(ctx context.Context) (docstore.Health, error) {
	_, err := a.layout()
	if hasCode(err, fault.CodeConfigInvalid) {
		return docstore.Health{Machine: unchecked(err, "no store was checked, since the settings of this machine are not known",
			"correct what the CONFIG_INVALID result names, then run kb doctor again")}, nil
	}
	if err != nil {
		return docstore.Health{}, err
	}
	file, cfg, err := a.config()
	var own []docstore.CheckResult
	switch {
	case hasCode(err, fault.CodeConfigInvalid):
		own = unchecked(err, "the checks used the default settings, so results about the commit author and the age of locks and checkouts may be wrong",
			"correct "+file.Path+" first, then run kb doctor again")
	case err != nil:
		return docstore.Health{}, err
	}
	// A config that cannot be loaded holds no settings, which is the defaults.
	opened, err := a.open(cfg.Settings(), nil)
	if err != nil {
		return docstore.Health{}, err
	}
	found, err := opened.Doctor(ctx)
	found.Machine = append(own, found.Machine...)
	return found, err
}

// unchecked is the results of a cause that cannot be loaded, and of what that
// means for the other checks.
func unchecked(cause error, problem, fix string) []docstore.CheckResult {
	p := fault.Payload(cause)
	return []docstore.CheckResult{
		{Level: docstore.LevelError, Code: p.Code, Problem: p.Message, Fix: p.Fix},
		{Level: docstore.LevelWarning, Code: docstore.CheckIncomplete, Problem: problem, Fix: fix},
	}
}

// namedIn returns the stores whose addresses the results of h can hold.
func namedIn(h docstore.Health) []docstore.Store {
	severalStores := slices.ContainsFunc(h.Machine, func(r docstore.CheckResult) bool {
		return r.Code == docstore.CheckInterruptedMove || r.Code == docstore.CheckDuplicateAlias
	})
	var out []docstore.Store
	for _, st := range h.Stores {
		if severalStores || len(st.Results) > 0 {
			out = append(out, st.Store)
		}
	}
	return out
}
