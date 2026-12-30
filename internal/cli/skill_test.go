package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newAgent is a machine on which claude-code is the one installed agent.
func newAgent(t *testing.T) *machine {
	t.Helper()
	m := newMachine(t)
	binary := filepath.Join(m.home, "claude")
	if err := os.WriteFile(binary, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	m.lookPath = func(name string) (string, error) {
		if name == "claude" {
			return binary, nil
		}
		return "", errors.New("not found")
	}
	return m
}

func TestSkillPrints(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.writeConfig("not a config")
	m.want(skillText, "", "skill")
	m.fails("INVALID_ARGUMENT", 2, "skill", "nosuch")
}

func TestSkillLifecycle(t *testing.T) {
	t.Parallel()
	for _, local := range []string{"", "--local"} {
		m := newAgent(t)
		m.cwd = t.TempDir()
		base, where := m.home, "the user's"
		run := func(verb string) result { return m.run("skill", verb) }
		if local != "" {
			base, where = m.cwd, "this project's"
			run = func(verb string) result { return m.run("skill", verb, local) }
		}
		dir := filepath.Join(base, ".claude", "skills", "kb")
		file := filepath.Join(dir, "SKILL.md")
		none := "not_installed: no agent kb knows has a copy of kb's skill in " + where + " skills directories\n"

		for _, step := range []struct {
			verb string
			want result
		}{
			{"list", result{stderr: none}},
			{"uninstall", result{stderr: none}},
			{"install", result{stdout: file + "\n"}},
			{"install", result{stdout: file + "\n"}},
			{"list", result{stdout: file + "\tclaude-code\n"}},
			{"uninstall", result{stdout: "removed\t" + dir + "\t\n"}},
			{"list", result{stderr: none}},
		} {
			if got := run(step.verb); got != step.want {
				t.Fatalf("skill %s %s\n got %+v\nwant %+v", step.verb, local, got, step.want)
			}
			if step.verb == "install" && read(t, file) != skillText {
				t.Error("the installed skill is not the one built in")
			}
		}
	}
}

// A command that finds no copy claims only what it searched, as another agent or
// the other location can have one.
func TestSkillNoCopyFound(t *testing.T) {
	t.Parallel()
	const (
		known   = "not_installed: no agent kb knows has a copy of kb's skill in "
		named   = "not_installed: none of the agents named has a copy of kb's skill in "
		user    = "the user's skills directories\n"
		project = "this project's skills directories\n"
	)
	m := newAgent(t)
	m.cwd = t.TempDir()
	dir := filepath.Join(m.home, ".codex", "skills", "kb")
	file := filepath.Join(dir, "SKILL.md")
	m.want(file+"\n", "", "skill", "install", "codex")
	m.want("", named+user, "skill", "uninstall", "claude-code")
	m.want("", known+project, "skill", "list", "--local")
	m.want("", known+project, "skill", "uninstall", "--local")
	m.want("", named+project, "skill", "uninstall", "codex", "--local")
	if read(t, file) != skillText {
		t.Error("the copy of the agent that is not installed changed")
	}
	m.want("removed\t"+dir+"\t\n", "", "skill", "uninstall", "codex")
	m.want("", known+user, "skill", "list")
	m.want("", known+user, "skill", "uninstall")
}

// A copy whose agent is not found here is still listed, with no agents, and
// removed when no agent is named.
func TestSkillCopyWithoutInstalledAgent(t *testing.T) {
	t.Parallel()
	m := newAgent(t)
	dir := filepath.Join(m.home, ".codex", "skills", "kb")
	file := filepath.Join(dir, "SKILL.md")
	m.want(file+"\n", "", "skill", "install", "codex")
	m.want(file+"\t\n", "", "skill", "list")
	m.want("removed\t"+dir+"\t\n", "", "skill", "uninstall")
}

func TestSkillErrors(t *testing.T) {
	t.Parallel()
	m := newAgent(t)
	if got := m.fails("AGENT_UNKNOWN", 2, "skill", "install", "nobody"); !strings.Contains(got.stderr, "claude-code") {
		t.Errorf("stderr %q does not name the agents", got.stderr)
	}
	foreign := filepath.Join(m.home, ".claude", "skills", "kb", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(foreign), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, foreign, "---\nname: other\ndescription: x\n---\n")
	m.fails("CONFLICT", 5, "skill", "install")
	if got := m.run("skill", "uninstall"); got.exit != 0 || !strings.HasPrefix(got.stdout, "kept\t"+filepath.Dir(foreign)+"\t") {
		t.Errorf("uninstall = %+v, want the other skill kept", got)
	}
	m.lookPath = func(string) (string, error) { return "", errors.New("not found") }
	m.fails("NO_AGENTS", 2, "skill", "install")
}

// What was written or removed before a failure is printed beside the error.
func TestSkillStoppedPartway(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	m := newAgent(t)
	first := filepath.Join(m.home, ".claude", "skills", "kb")
	locked := filepath.Join(m.home, ".codex", "skills")
	agents := []string{"codex", "claude-code"}
	lock := func(mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(locked, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	lock(0o500)
	t.Cleanup(func() { lock(0o700) })
	got := m.run(append([]string{"skill", "install"}, agents...)...)
	if got.stdout != filepath.Join(first, "SKILL.md")+"\n" || got.exit != 2 {
		t.Errorf("install = %+v, want the one path written and exit 2", got)
	}
	has(t, got, "NO_SKILLS_ROOT", locked)

	lock(0o700)
	if got := m.run(append([]string{"skill", "install"}, agents...)...); got.exit != 0 {
		t.Fatalf("install = %+v", got)
	}
	lock(0o500)
	got = m.run(append([]string{"skill", "uninstall"}, agents...)...)
	if got.stdout != "removed\t"+first+"\t\n" || got.exit == 0 {
		t.Errorf("uninstall = %+v, want the one removal and a failure", got)
	}
}
