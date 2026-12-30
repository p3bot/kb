package cli

import (
	"context"
	_ "embed"
	"strings"

	"github.com/spf13/cobra"

	"github.com/p3bot/x/clikit/output"
	"github.com/p3bot/x/skill"
	"github.com/p3bot/x/skill/catalog"

	"github.com/p3bot/kb/internal/render"
)

//go:embed SKILL.md
var skillText string

const namedAgentsHelp = `A named agent need not be installed. A name that kb does not know is refused, with
the names it does.`

const localHelp = "Use the skills directories of the project in the working directory"

func kbSkill() (skill.Skill, error) { return skill.New("kb", skillText) }

func (a *app) newSkillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill",
		Short: "Print or install kb's agent skill",
		Long: `Print kb's agent skill, the SKILL.md that teaches an agent to use kb.

Its subcommands manage copies of it in the skills directories of agents:
install writes them, list shows them, and uninstall removes them. A copy is
not updated with kb: run kb skill install again after a new version.`,
		Example: `  kb skill
  kb skill install
  kb skill list`,
		Args: onlySubcommands,
		RunE: a.run(func(context.Context, []string) (reply, error) {
			s, err := kbSkill()
			if err != nil {
				return reply{}, err
			}
			return reply{out: render.Raw(s.Text())}, nil
		}),
	}
	cmd.AddCommand(a.newSkillInstallCmd(), a.newSkillListCmd(), a.newSkillUninstallCmd())
	return cmd
}

func (a *app) newSkillInstallCmd() *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:   "install [<agent>...]",
		Short: "Install the skill for agents",
		Long: `Write kb's skill to the skills directory of each agent, and print the path of each
file written. A copy that kb installed before is replaced. A different skill in
its place is left as it is, and nothing is then written.

With no agent named, the agents are those installed on this machine. ` + namedAgentsHelp,
		Example: `  kb skill install
  kb skill install claude-code
  kb skill install --local`,
		Args: cobra.ArbitraryArgs,
		RunE: a.run(func(_ context.Context, agents []string) (reply, error) {
			s, err := kbSkill()
			if err != nil {
				return reply{}, err
			}
			written, err := s.Install(a.agentEnv(), location(local), agents)
			return skillRows(written, err, noCopy(len(agents) > 0, local), []string{"path"}, func(path string) []string { return []string{path} })
		}),
	}
	cmd.Flags().BoolVar(&local, "local", false, localHelp)
	return cmd
}

func (a *app) newSkillListCmd() *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the installed copies of the skill",
		Long: `List the copies of kb's skill in the skills directories of every agent kb knows, as
tab-separated values with no header: the path of the file, and the agents installed
on this machine that read it, comma-separated. The agents are empty when no agent
found here reads the copy, as when an agent was removed or is not on PATH. A
not_installed: notice says that there is no copy in the directories searched.`,
		Example: `  kb skill list
  kb skill list --local`,
		Args: arguments(nil),
		RunE: a.run(func(context.Context, []string) (reply, error) {
			s, err := kbSkill()
			if err != nil {
				return reply{}, err
			}
			copies, err := s.List(a.agentEnv(), location(local))
			return skillRows(copies, err, noCopy(false, local), []string{"path", "agents"}, func(c skill.Copy) []string {
				return []string{c.Path, strings.Join(c.Agents, ",")}
			})
		}),
	}
	cmd.Flags().BoolVar(&local, "local", false, localHelp)
	return cmd
}

func (a *app) newSkillUninstallCmd() *cobra.Command {
	var local bool
	cmd := &cobra.Command{
		Use:   "uninstall [<agent>...]",
		Short: "Remove the installed copies of the skill",
		Long: `Remove kb's skill from the skills directories of agents, and list what was found as
tab-separated values with no header: removed or kept, the directory, and why it
was kept. A directory is kept when it holds anything but kb's own skill, or when
an agent that was not named reads it too. A not_installed: notice says that there
was nothing to remove in the directories searched.

With no agent named, every copy of kb's skill is removed, whether or not its agent
is installed. ` + namedAgentsHelp,
		Example: `  kb skill uninstall
  kb skill uninstall claude-code
  kb skill uninstall --local`,
		Args: cobra.ArbitraryArgs,
		RunE: a.run(func(_ context.Context, agents []string) (reply, error) {
			s, err := kbSkill()
			if err != nil {
				return reply{}, err
			}
			tried, err := s.Uninstall(a.agentEnv(), location(local), agents)
			var found []skill.Removal
			for _, r := range tried {
				if r.Outcome != skill.Absent {
					found = append(found, r)
				}
			}
			return skillRows(found, err, noCopy(len(agents) > 0, local), []string{"outcome", "directory", "reason"}, func(r skill.Removal) []string {
				return []string{string(r.Outcome), r.Dir, r.Reason}
			})
		}),
	}
	cmd.Flags().BoolVar(&local, "local", false, localHelp)
	return cmd
}

// skillRows is the reply of a skill command that found or changed items before
// it ended with err. none is the notice when there are no items and no error.
func skillRows[T any](items []T, err error, none string, columns []string, cells func(T) []string) (reply, error) {
	if len(items) == 0 {
		if err != nil {
			return reply{}, err
		}
		return reply{notices: []render.Notice{{Token: render.TokenNotInstalled, Message: none}}}, nil
	}
	selected, fieldsErr := render.Fields(nil, columns, columns)
	if fieldsErr != nil {
		return reply{}, fieldsErr
	}
	return reply{out: output.NewTable(selected, items, func(item T) map[string]any {
		row := map[string]any{}
		for i, cell := range cells(item) {
			row[columns[i]] = cell
		}
		return row
	})}, err
}

// noCopy says that a command found no copy of the skill. It claims only what the
// command searched: the agents named, or else every agent known, at one location.
func noCopy(named, local bool) string {
	who, where := "no agent kb knows", "the user's skills directories"
	if named {
		who = "none of the agents named"
	}
	if local {
		where = "this project's skills directories"
	}
	return who + " has a copy of kb's skill in " + where
}

func location(local bool) skill.Location {
	if local {
		return skill.Local
	}
	return skill.Global
}

func (a *app) agentEnv() catalog.Env {
	env := catalog.Env{LookPath: a.sys.host.LookPath, GOOS: a.sys.dirs.GOOS}
	env.Home, env.HomeErr = a.sys.dirs.HomeDir()
	env.WorkingDir, env.WorkingDirErr = a.sys.getwd()
	return env
}
