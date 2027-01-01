package cli

import (
	"context"
	"errors"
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
	m.store("")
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
	m := newAuthor(t)
	before := m.config()
	for _, args := range [][]string{{"get", "stores.later.readonly"}, {"set", "stores.later.readonly", "true"}, {"unset", "stores.later.readonly"}} {
		has(t, m.fails("NOT_FOUND", 3, append([]string{"config"}, args...)...), "later", "Fix:  run kb store list ")
	}
	if m.config() != before {
		t.Errorf("config = %q, want it unchanged", m.config())
	}
}

func TestConfigOfAStore(t *testing.T) {
	t.Parallel()
	m := newAuthor(t)
	m.store("work")
	before := m.config()
	m.want("\n", "", "config", "get", "stores.acme.sync-ttl")
	m.want("1h\n", "settings: stores.work.sync-ttl had no value\n", "config", "set", "stores.work.sync-ttl", "1h")
	for _, name := range []string{"work", "acme"} {
		m.want("1h\n", "", "config", "get", "stores."+name+".sync-ttl")
	}
	m.want("2h\n", "settings: stores.acme.sync-ttl was 1h\n", "config", "set", "stores.acme.sync-ttl", "120m")
	m.want("2h\n", "settings: stores.acme.sync-ttl was 2h\n", "config", "set", "stores.acme.sync-ttl", "2h")
	if m.config() != before || m.run("config", "get").stdout != before {
		t.Errorf("config = %q, want nothing of a store in it", m.config())
	}

	// What then applies is the setting of the whole machine.
	m.want("0\n", "settings: sync-ttl had no value\n", "config", "set", "sync-ttl", "0")
	m.want("0\n", "settings: stores.work.sync-ttl was 2h\n", "config", "unset", "stores.work.sync-ttl")
	m.want("Ada\n", "settings: stores.acme.author.name had no value\n", "config", "set", "stores.acme.author.name", "Ada")
	m.want("Test\n", "settings: stores.acme.author.name was Ada\n", "config", "unset", "stores.acme.author.name")
	m.want("a@example.com\n", "settings: stores.acme.author.email had no value\n", "config", "set", "stores.acme.author.email", "a@example.com")
	m.want("a@example.com\n", "", "config", "get", "stores.acme.author.email")
	m.want("test@example.com\n", "settings: stores.acme.author.email was a@example.com\n", "config", "unset", "stores.acme.author.email")
	m.want("false\n", "settings: stores.acme.readonly had no value\n", "config", "set", "stores.acme.readonly", "false")
	m.want("false\n", "", "config", "get", "stores.acme.readonly")
	m.want("false\n", "settings: stores.acme.readonly was false\n", "config", "unset", "stores.acme.readonly")
	m.want("\n", "", "config", "get", "stores.acme.readonly")
}

// The name of two stores names neither when both have an alias.
func TestConfigOfASharedName(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("home")
	m.store("work")
	got := m.fails("AMBIGUOUS", 2, "config", "set", "stores.acme.readonly", "true")
	if !strings.Contains(got.stderr, "Accepted: home, work") && !strings.Contains(got.stderr, "Accepted: work, home") {
		t.Errorf("stderr %q does not list the aliases", got.stderr)
	}
	m.want("true\n", "settings: stores.work.readonly had no value\n", "config", "set", "stores.work.readonly", "true")
	m.want("\n", "", "config", "get", "stores.home.readonly")
}

func TestConfigOfAStoreOfAnotherKind(t *testing.T) {
	t.Parallel()
	l := newLibrary(t)
	l.other("p3tk", ticketKind())
	l.want("true\n", "settings: stores.p3tk.readonly had no value\n", "config", "set", "stores.p3tk.readonly", "true")
	l.want("true\n", "", "config", "get", "stores.p3tk.readonly")
	if got := l.run("store", "get", "p3tk"); !strings.Contains(got.stdout, "read-only on this machine\ttrue\n") || got.exit != 0 {
		t.Errorf("store get = %+v", got)
	}
}

// A store keeps its settings when its alias changes, and loses them when it is
// forgotten.
func TestStoreSettingsLifetime(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.store("")
	m.run("config", "set", "stores.acme.sync-ttl", "1h")
	m.want("acme\n", "", "store", "alias", "acme", "pb")
	m.want("1h\n", "", "config", "get", "stores.pb.sync-ttl")
	m.want("acme\n", "alias: pb was cleared\n", "store", "alias", "acme", "--clear")
	m.want("1h\n", "", "config", "get", "stores.acme.sync-ttl")
	hasNot(t, m.run("store", "forget", "acme", "--force"), "settings:")
	m.store("")
	m.want("\n", "", "config", "get", "stores.acme.sync-ttl")
}

// A change that landed is told with the error that came after it.
func TestConfigSetThenFailed(t *testing.T) {
	t.Parallel()
	on := true
	done := docstore.ChangedSettings{Store: hostedStore("acme"), After: docstore.StoreSettings{ReadOnly: &on}}
	got := withStub(t, stub{settings: done, err: carried(errors.New("disk full"), done)}).run("config", "set", "stores.acme.readonly", "true")
	if got.stdout != "true\n" || got.exit != 1 {
		t.Errorf("config set = %+v", got)
	}
	has(t, got, "settings: stores.acme.readonly had no value\n", "Error: disk full")
	withStub(t, stub{err: errors.New("disk full")}).fails("UNKNOWN", 1, "config", "unset", "stores.acme.readonly")
}

func TestConfigHoldsNoStoreSettings(t *testing.T) {
	t.Parallel()
	const text = "stores: acme: readonly: true\n"
	m := newMachine(t)
	m.writeConfig(text)
	for _, args := range [][]string{{"config", "get"}, {"config", "get", "stores.acme.readonly"}, {"store", "list"}, {"list"}} {
		has(t, m.fails("CONFIG_INVALID", 78, args...), "remove the stores field from "+m.configPath(), "kb config set stores.<name>.<setting> <value>")
	}
	if m.config() != text {
		t.Errorf("config = %q, want it unchanged", m.config())
	}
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
