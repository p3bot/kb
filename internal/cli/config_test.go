package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/doc/docstore"
)

func TestConfigMachineKeys(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.want("", "", "config", "get")
	m.want("\n", "", "config", "get", "sync-ttl")
	m.want("10m\n", "settings: sync-ttl had no value\n", "config", "set", "sync-ttl", "10m")
	m.want("10m\n", "", "config", "get", "sync-ttl")
	m.want("1h\n", "settings: sync-ttl was 10m\n", "config", "set", "sync-ttl", "1h")
	m.want("\"sync-ttl\": \"1h\"\n", "", "config", "get")
	m.want("5m\n", "settings: sync-ttl was 1h\n", "config", "unset", "sync-ttl")
	m.want("5m\n", "settings: sync-ttl had no value\n", "config", "unset", "sync-ttl")
	m.want("0\n", "settings: lock-age-warning had no value\n", "config", "set", "lock-age-warning", "0")
	m.want("24h\n", "settings: lock-age-warning was 0\n", "config", "unset", "lock-age-warning")
}

func TestConfigUnsetAuthor(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	if err := os.WriteFile(filepath.Join(m.home, "identity"), []byte("[user]\n\tname = Included\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.home, ".gitconfig"), []byte("[include]\n\tpath = identity\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.want("Grant\n", "settings: author.name had no value\n", "config", "set", "author.name", "Grant")
	m.want("Included\n", "settings: author.name was Grant\n", "config", "unset", "author.name")
	m.want("\n", "settings: author.email had no value\n", "config", "unset", "author.email")
	m.want("Included\n", "settings: stores.acme.author.name had no value\n", "config", "unset", "stores.acme.author.name")

	m.want("Grant\n", "settings: author.name had no value\n", "config", "set", "author.name", "Grant")
	before := m.config()
	if err := os.WriteFile(filepath.Join(m.home, ".gitconfig"), []byte("[broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m.fails("UNKNOWN", 1, "config", "unset", "author.name"); !strings.Contains(got.stderr, "gitconfig") {
		t.Errorf("stderr %q does not name the git config that cannot be read", got.stderr)
	}
	if m.config() != before {
		t.Errorf("config = %q, want it unchanged", m.config())
	}
}

func TestConfigErrors(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	if got := m.fails("NOT_FOUND", 3, "config", "get", "colour"); !strings.Contains(got.stderr, "stores.<name>.readonly") {
		t.Errorf("stderr %q does not list the keys", got.stderr)
	}
	for _, key := range []string{"stores.acme", "stores.acme.lock-age-warning", "readonly", ""} {
		m.fails("NOT_FOUND", 3, "config", "set", key, "1h")
	}
	for _, args := range [][]string{
		{"sync-ttl", "1.5h"}, {"lock-age-warning", ""}, {"author.name", ""}, {"stores.acme.readonly", "yes"},
		{"author.name", " \t"}, {"author.email", " "}, {"author.name", "Grant <grant@example.com>"}, {"author.email", "a>b"},
		{"author.name", "a\nb"}, {"stores.acme.author.email", "a\nb"},
		{"stores.Acme.readonly", "true"}, {"stores..readonly", "true"},
	} {
		m.fails("INVALID_ARGUMENT", 2, append([]string{"config", "set"}, args...)...)
	}
	if got := m.config(); got != "" {
		t.Errorf("config = %q, want none", got)
	}
}

func TestConfigMalformed(t *testing.T) {
	t.Parallel()
	const text = "\"sync-ttl\": 10\n"
	m := newMachine(t)
	m.writeConfig(text)
	for _, args := range [][]string{{"get"}, {"get", "sync-ttl"}, {"set", "sync-ttl", "1m"}, {"unset", "sync-ttl"}} {
		m.fails("CONFIG_INVALID", 78, append([]string{"config"}, args...)...)
	}
	if got := m.config(); got != text {
		t.Errorf("config = %q, want it unchanged", got)
	}
}

func TestConfigWithoutHome(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.home = ""
	for _, args := range [][]string{{"get"}, {"get", "sync-ttl"}} {
		m.fails("CONFIG_INVALID", 78, append([]string{"config"}, args...)...)
	}
}

func TestConfigKeyOfUnknownStore(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	const unknown = "settings: no store is registered as later; no registered store changes\n"
	m.want("true\n", "settings: stores.later.readonly had no value\n"+unknown, "config", "set", "stores.later.readonly", "true")
	m.want("true\n", "", "config", "get", "stores.later.readonly")
	m.want("false\n", "settings: stores.later.readonly was true\n", "config", "unset", "stores.later.readonly")

	m.store("work")
	m.want("true\n", "settings: stores.later.readonly had no value\n"+unknown, "config", "set", "stores.later.readonly", "true")
}

func TestConfigOneStore(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("work")
	m.want("1h\n", "settings: stores.acme.sync-ttl had no value\nsettings: stores.work.sync-ttl saved as stores.acme.sync-ttl\n",
		"config", "set", "stores.work.sync-ttl", "1h")
	if got, want := m.config(), "stores: \"acme\": \"sync-ttl\": \"1h\"\n"; got != want {
		t.Errorf("config = %q, want %q", got, want)
	}
	m.want("1h\n", "", "config", "get", "stores.work.sync-ttl")
	m.want("1h\n", "", "config", "get", "stores.acme.sync-ttl")
	m.want("1h\n", "settings: stores.acme.sync-ttl was 1h\n", "config", "set", "stores.acme.sync-ttl", "1h")

	m.want("0\n", "settings: sync-ttl had no value\n", "config", "set", "sync-ttl", "0")
	m.want("0\n", "settings: stores.acme.sync-ttl was 1h\n", "config", "unset", "stores.work.sync-ttl")
}

// A setting can be left under an alias from when the store's name was shared.
func TestConfigLeftoverAliasKey(t *testing.T) {
	t.Parallel()
	const left = "stores: work: readonly: true\nstores: acme: readonly: false\n"
	m := newMachine(t)
	m.store("work")
	m.writeConfig(left)
	m.want("true\n", "", "config", "get", "stores.acme.readonly")
	m.want("false\n", "settings: stores.acme.readonly was true\nsettings: stores.work.readonly saved as stores.acme.readonly\n",
		"config", "set", "stores.work.readonly", "false")
	if got, want := m.config(), "stores: acme: readonly: false\n"; got != want {
		t.Errorf("config = %q, want %q", got, want)
	}

	m.writeConfig(left)
	m.want("false\n", "settings: stores.acme.readonly was true\n", "config", "unset", "stores.acme.readonly")
	if got := m.config(); got != "" {
		t.Errorf("config = %q, want both copies gone", got)
	}
}

func TestConfigOneOfTwoAliased(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	m.store("work")
	m.want("2m\n", "settings: stores.work.sync-ttl had no value\n", "config", "set", "stores.work.sync-ttl", "2m")
	m.want("true\n", "settings: stores.acme.readonly had no value\n", "config", "set", "stores.acme.readonly", "true")
	m.want("true\n", "", "config", "get", "stores.acme.readonly")
	m.want("\n", "", "config", "get", "stores.work.readonly")
	m.want("\n", "", "config", "get", "stores.acme.sync-ttl")
	m.want("5m\n", "settings: stores.work.sync-ttl was 2m\n", "config", "unset", "stores.work.sync-ttl")
	m.want("false\n", "settings: stores.work.readonly had no value\n", "config", "unset", "stores.work.readonly")
}

func TestConfigBothAliased(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("home")
	m.store("work")
	const shared = "stores: acme: readonly: true\n"
	m.writeConfig(shared)

	got := m.fails("AMBIGUOUS", 2, "config", "set", "stores.acme.readonly", "false")
	if !strings.Contains(got.stderr, "Accepted: home, work") && !strings.Contains(got.stderr, "Accepted: work, home") {
		t.Errorf("stderr %q does not list the aliases", got.stderr)
	}
	if m.config() != shared {
		t.Errorf("config = %q, want it unchanged", m.config())
	}

	still := "settings: stores.acme.readonly still applies true\n"
	m.want("false\n", "settings: stores.work.readonly had no value\n"+still, "config", "set", "stores.work.readonly", "false")
	m.want("true\n", "", "config", "get", "stores.work.readonly")
	m.want("true\n", "settings: stores.work.readonly was false\n"+still, "config", "unset", "stores.work.readonly")
	m.want("true\n", "", "config", "get", "stores.acme.readonly")
	m.want("false\n", "settings: stores.acme.readonly was true\n", "config", "unset", "stores.acme.readonly")
	m.want("1h\n", "settings: stores.home.sync-ttl had no value\n", "config", "set", "stores.home.sync-ttl", "1h")
	m.want("5m\n", "settings: stores.acme.sync-ttl had no value\n", "config", "unset", "stores.acme.sync-ttl")
	m.want("1h\n", "", "config", "get", "stores.home.sync-ttl")
}

// The settings kb saves reach docstore, which refuses a write to a store that is
// read-only here.
func TestConfigReachesDocstore(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("work")
	m.run("config", "set", "stores.work.readonly", "true")
	var opened stores
	m.open = func(opts docstore.Options) (stores, error) {
		var err error
		opened, err = openDocstore(opts)
		return opened, err
	}
	m.run("config", "get", "stores.work.readonly")
	_, err := opened.(*docstore.Stores).CreateWithBody(context.Background(), "acme:doc", []byte("# Doc\n"))
	if p := fault.Payload(err); p == nil || p.Code != docstore.CodeReadOnly.String() {
		t.Errorf("a write to the store = %v, want READONLY", err)
	}
}
