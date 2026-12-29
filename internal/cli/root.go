package cli

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/p3bot/x/clikit/fault"
)

const (
	debugVariable = "KB_DEBUG"

	rootLong = `kb keeps documents for AI agents in stores, each one a git repository.

Results go to stdout. Notices, one per line as "<token>: <message>", and errors
go to stderr. kb never prompts. A command that waits for GitHub's rate limit
prints a rate_limit_wait: notice as the wait starts, then goes on by itself.

Exit codes: 0 success, 1 failure, 2 usage, 3 not found, 4 permission,
5 conflict, 75 transient (retry can help), 78 configuration, and 128 plus the
signal number when a signal ends the run.

Environment: KB_DEBUG=1 is --debug. GITHUB_TOKEN is the token for GitHub, and
without it kb runs gh auth token. HTTPS_PROXY, NO_PROXY, and SSL_CERT_FILE are the
only network settings; those in the git config are ignored.`
)

// Help lists commands in the order they are added. Cobra's switch is for the
// whole process, so setting it for each tree would be a race.
func init() {
	cobra.EnableCommandSorting = false
}

func (a *app) newRoot() *cobra.Command {
	root := group("kb", "Agent knowledge base", `  kb store list
  kb search login token
  kb checkout acme:designs/login`)
	help := a.newHelpCmd()
	root.SetHelpCommand(help)
	addSection(root, "Find and read:", a.newListCmd(), a.newSearchCmd(), a.newGetCmd())
	addSection(root, "Edit:", a.newCreateCmd(), a.newCheckoutCmd(), a.newDiffCmd(), a.newAttachCmd(),
		a.newCheckinCmd(), a.newDiscardCmd(), a.newLockCmd())
	addSection(root, "Organise:", a.newMetaCmd(), a.newOrderCmd(), a.newMoveCmd(), a.newDeleteCmd())
	addSection(root, "Stores:", a.newStoreCmd(), a.newSyncCmd(), a.newReindexCmd())
	addSection(root, "Setup and help:", a.newDoctorCmd(), a.newConfigCmd(), a.newSkillCmd(), help)
	root.Long = rootLong
	root.SilenceErrors = true
	root.SilenceUsage = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentPreRunE = a.setup
	root.PersistentFlags().BoolVar(&a.debug, "debug", false, "Write each git run and host request to stderr, with its timing, and the HTTP status of a request")
	root.PersistentFlags().BoolP("version", "v", false, "Print the version")
	root.SetVersionTemplate("kb version {{.Version}}\n")
	setVersion(root, a.sys.version.Version)
	return root
}

// addSection adds cmds to root under a heading of its help. Sections, and the
// commands in each, are listed in the order they are added.
func addSection(root *cobra.Command, title string, cmds ...*cobra.Command) {
	root.AddGroup(&cobra.Group{ID: title, Title: title})
	for _, cmd := range cmds {
		cmd.GroupID = title
	}
	root.AddCommand(cmds...)
}

// setVersion makes --version work on every command, as Cobra answers it only
// for one with a version of its own.
func setVersion(cmd *cobra.Command, v string) {
	cmd.Version = v
	for _, sub := range cmd.Commands() {
		setVersion(sub, v)
	}
}

// setup runs before every command, once its arguments are known to be valid.
func (a *app) setup(cmd *cobra.Command, _ []string) error {
	if err := checkRequiredFlags(cmd); err != nil {
		return err
	}
	if err := checkEmptyFlags(cmd); err != nil {
		return err
	}
	if !cmd.Flags().Changed("debug") {
		on, err := a.sys.mode.Bool(debugVariable)
		if err != nil {
			return err
		}
		a.debug = on
	}
	if a.debug {
		a.log = slog.New(slog.NewTextHandler(a.sys.stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	a.log.Debug("run", "command", cmd.CommandPath(), "version", a.sys.version.Version, "revision", a.sys.version.Revision)
	return nil
}

// run is a command's own code as Cobra calls it.
func (a *app) run(f func(ctx context.Context, args []string) (reply, error)) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		a.started = true
		var err error
		a.reply, err = f(cmd.Context(), args)
		return err
	}
}

// helpOnly is the annotation of a command that only holds others.
const helpOnly = "help-only"

// group returns a command that only holds others, and prints its help when it is
// run without one.
func group(use, short, example string, subs ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:         use,
		Short:       short,
		Example:     example,
		Args:        onlySubcommands,
		Annotations: map[string]string{helpOnly: ""},
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(subs...)
	return cmd
}

// onlySubcommands refuses an argument to a command that holds others, since it
// can only be a command that does not exist.
func onlySubcommands(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	return errUnknownCommand(cmd, args[0])
}

func errUnknownCommand(parent *cobra.Command, name string) error {
	var names []string
	for _, sub := range parent.Commands() {
		if sub.IsAvailableCommand() {
			names = append(names, sub.Name())
		}
	}
	return fault.CodeInvalidArgument.New(fmt.Sprintf("%s has no command %q", parent.CommandPath(), name),
		"run "+parent.CommandPath()+" --help").WithValidValues(names...)
}

// newHelpCmd replaces Cobra's, which exits 0 for a command that does not exist.
func (a *app) newHelpCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "help [<command>...]",
		Short: "Print the help of a command",
		Example: `  kb help checkout
  kb help store config`,
		RunE: func(cmd *cobra.Command, args []string) error {
			target := cmd.Root()
			for _, name := range args {
				sub, _, err := target.Find([]string{name})
				if err != nil || sub == target {
					return errUnknownCommand(target, name)
				}
				target = sub
			}
			target.InitDefaultHelpFlag()
			return target.Help()
		},
	}
}

// arguments checks a command's positionals: every one of required, then at most
// the optional ones, or any number when the last required one ends in "...".
func arguments(required []string, optional ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		help := "run " + cmd.CommandPath() + " --help"
		if len(args) < len(required) {
			missing := required[len(args):]
			return fault.CodeInputRequired.New(fmt.Sprintf("%s needs %s", cmd.CommandPath(), strings.Join(missing, " and ")),
				"run "+cmd.CommandPath()+" "+strings.Join(required, " "))
		}
		variadic := len(required) > 0 && strings.HasSuffix(required[len(required)-1], "...")
		if most := len(required) + len(optional); len(args) > most && !variadic {
			return fault.CodeInvalidArgument.New(
				fmt.Sprintf("%s takes at most %d arguments, and %d were given", cmd.CommandPath(), most, len(args)),
				"quote a value that has spaces in it, or "+help)
		}
		return nil
	}
}

// checkRequiredFlags reports flags marked with MarkFlagRequired that are not
// set. Cobra's own check runs later, and its error cannot be told from others.
func checkRequiredFlags(cmd *cobra.Command) error {
	var missing []string
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if required := f.Annotations[cobra.BashCompOneRequiredFlag]; len(required) > 0 && required[0] == "true" && !f.Changed {
			missing = append(missing, "--"+f.Name)
		}
	})
	if len(missing) == 0 {
		return nil
	}
	return fault.CodeInputRequired.New(fmt.Sprintf("%s needs %s", cmd.CommandPath(), strings.Join(missing, " and ")),
		"run "+cmd.CommandPath()+" --help")
}

// checkEmptyFlags refuses a flag given with an empty value, as an unset shell
// variable leaves it, which would otherwise read as the flag's default.
func checkEmptyFlags(cmd *cobra.Command) error {
	var empty []string
	cmd.Flags().Visit(func(f *pflag.Flag) {
		list, isList := f.Value.(pflag.SliceValue)
		if f.Value.String() == "" || (isList && (len(list.GetSlice()) == 0 || slices.Contains(list.GetSlice(), ""))) {
			empty = append(empty, "--"+f.Name)
		}
	})
	if len(empty) == 0 {
		return nil
	}
	return fault.CodeInvalidArgument.New(fmt.Sprintf("%s was given an empty value for %s", cmd.CommandPath(), strings.Join(empty, " and ")),
		"give a value, or leave the flag out")
}
