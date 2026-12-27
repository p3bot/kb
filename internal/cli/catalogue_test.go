package cli

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/p3bot/x/git/gitlock"
)

var (
	commandWord = regexp.MustCompile(`^[a-z][a-z-]*$`)
	flagName    = regexp.MustCompile(`--([a-z][a-z-]*)`)
	inlineCode  = regexp.MustCompile("`([^`\n]+)`")
)

func tree(t *testing.T) *cobra.Command {
	t.Helper()
	return newApp(newMachine(t).system(nil, nil)).newRoot()
}

// flagsOf returns the flags that line names, which its comment does not count
// towards.
func flagsOf(line string) []string {
	line, _, _ = strings.Cut(line, " #")
	var names []string
	for _, m := range flagName.FindAllStringSubmatch(line, -1) {
		names = append(names, m[1])
	}
	return names
}

// commandOf returns the command that line runs, and what line names that the
// tree under root does not have.
func commandOf(root *cobra.Command, line string) (*cobra.Command, []string) {
	line, _, _ = strings.Cut(line, " #")
	words := strings.Fields(line)
	if len(words) == 0 || words[0] != root.Name() {
		return nil, []string{"not a kb command: " + line}
	}
	cmd := root
	words = words[1:]
	for len(words) > 0 && cmd.HasSubCommands() && commandWord.MatchString(words[0]) {
		i := slices.IndexFunc(cmd.Commands(), func(c *cobra.Command) bool { return c.Name() == words[0] })
		if i < 0 {
			return nil, []string{"no such command: " + line}
		}
		cmd, words = cmd.Commands()[i], words[1:]
	}
	var problems []string
	for _, name := range flagsOf(strings.Join(words, " ")) {
		if cmd.Flags().Lookup(name) == nil && cmd.InheritedFlags().Lookup(name) == nil && name != "help" {
			problems = append(problems, cmd.CommandPath()+" has no flag --"+name)
		}
	}
	return cmd, problems
}

func walk(cmd *cobra.Command, visit func(*cobra.Command)) {
	visit(cmd)
	for _, sub := range cmd.Commands() {
		walk(sub, visit)
	}
}

// needsLine reports whether the catalogue must have a line for cmd. The skill
// commands manage the skill itself, which its reader already has.
func needsLine(cmd *cobra.Command) bool {
	_, only := cmd.Annotations[helpOnly]
	return !only && cmd.Name() != "help" && !strings.HasPrefix(cmd.CommandPath()+" ", "kb skill ")
}

// drift returns how the lines of a catalogue differ from the tree under root.
func drift(root *cobra.Command, catalogue []string) []string {
	var problems []string
	// named is the flags that the lines of each command with a line name.
	named := map[*cobra.Command][]string{}
	for _, line := range catalogue {
		if line == "" {
			continue
		}
		cmd, wrong := commandOf(root, line)
		problems = append(problems, wrong...)
		named[cmd] = append(named[cmd], flagsOf(line)...)
	}
	walk(root, func(cmd *cobra.Command) {
		flags, covered := named[cmd]
		if !covered {
			if needsLine(cmd) {
				problems = append(problems, "no line for "+cmd.CommandPath())
			}
			return
		}
		cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if !f.Hidden && f.Name != "help" && f.Name != "version" && !slices.Contains(flags, f.Name) {
				problems = append(problems, "no line of "+cmd.CommandPath()+" names --"+f.Name)
			}
		})
	})
	return problems
}

func catalogue(t *testing.T) []string {
	t.Helper()
	_, rest, ok := strings.Cut(skillText, "\n## Commands\n\n```\n")
	block, _, closed := strings.Cut(rest, "\n```\n")
	if !ok || !closed {
		t.Fatal("SKILL.md has no block of commands")
	}
	return strings.Split(block, "\n")
}

func TestSkillCatalogueMatchesTree(t *testing.T) {
	t.Parallel()
	for _, p := range drift(tree(t), catalogue(t)) {
		t.Error(p)
	}
}

func TestDrift(t *testing.T) {
	t.Parallel()
	root, good := tree(t), catalogue(t)
	walk(root, func(cmd *cobra.Command) {
		if !needsLine(cmd) {
			return
		}
		without := slices.DeleteFunc(slices.Clone(good), func(line string) bool {
			named, _ := commandOf(root, line)
			return named == cmd
		})
		if got := drift(root, without); !slices.Equal(got, []string{"no line for " + cmd.CommandPath()}) {
			t.Errorf("without %s: %q", cmd.CommandPath(), got)
		}
	})
	for _, line := range []string{"kb repair", "kb store tag list <store>", "kb get <document> --json"} {
		if got := drift(root, append(slices.Clone(good), line)); len(got) != 1 {
			t.Errorf("with %q: %q, want one problem", line, got)
		}
	}
	// The comment on the line of kb store forget names --force too.
	for _, gone := range []struct{ command, text, flag string }{
		{"kb list", " [--recursive]", "recursive"},
		{"kb store forget", " [--force]", "force"},
	} {
		without := slices.Clone(good)
		for i, line := range without {
			if strings.HasPrefix(line, gone.command+" ") {
				without[i] = strings.Replace(line, gone.text, "", 1)
			}
		}
		want := []string{"no line of " + gone.command + " names --" + gone.flag}
		if got := drift(root, without); !slices.Equal(got, want) {
			t.Errorf("without --%s: %q, want %q", gone.flag, got, want)
		}
	}
}

// Every command that text tells its reader to run exists.
func TestNamedCommandsExist(t *testing.T) {
	t.Parallel()
	root := tree(t)
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"SKILL.md": skillText, "README.md": string(readme)} {
		var lines []string
		fenced := false
		for line := range strings.Lines(text) {
			line = strings.TrimPrefix(strings.TrimSpace(line), "$ ")
			switch {
			case strings.HasPrefix(line, "```"):
				fenced = !fenced
			case fenced:
				lines = append(lines, line)
			default:
				for _, m := range inlineCode.FindAllStringSubmatch(line, -1) {
					lines = append(lines, m[1])
				}
			}
		}
		checked := 0
		for _, line := range lines {
			if !strings.HasPrefix(line, "kb ") {
				continue
			}
			checked++
			if _, problems := commandOf(root, line); len(problems) > 0 {
				t.Errorf("%s: %q", name, problems)
			}
		}
		if checked == 0 {
			t.Errorf("%s names no command", name)
		}
	}

	v := reflect.ValueOf(vocabulary())
	checked := 0
	for i := range v.NumField() {
		template, ok := v.Field(i).Interface().(gitlock.Template)
		if !ok {
			continue
		}
		checked++
		if _, problems := commandOf(root, template.Expand(gitlock.Placeholder("<x>"))); len(problems) > 0 {
			t.Errorf("vocabulary %s: %q", v.Type().Field(i).Name, problems)
		}
	}
	if checked == 0 {
		t.Error("the vocabulary has no command")
	}
}

func TestEveryCommandHasExamples(t *testing.T) {
	t.Parallel()
	root := tree(t)
	walk(root, func(cmd *cobra.Command) {
		examples := strings.Split(cmd.Example, "\n")
		if len(examples) < 2 || len(examples) > 3 {
			t.Errorf("%s has %d examples, want two or three", cmd.CommandPath(), len(examples))
		}
		_, isGroup := cmd.Annotations[helpOnly]
		for _, line := range examples {
			named, problems := commandOf(root, line)
			if len(problems) > 0 {
				t.Errorf("%s: %q", cmd.CommandPath(), problems)
			} else if !isGroup && cmd.Name() != "skill" && named != cmd {
				t.Errorf("%s has an example of %s", cmd.CommandPath(), named.CommandPath())
			}
		}
	})
}
