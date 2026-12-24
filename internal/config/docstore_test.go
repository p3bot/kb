package config

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3bot/x/clikit/duration"
	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/gitcli"
)

// sharedNames is each way that stores of one name can be registered, as their
// aliases.
var sharedNames = map[string][]string{
	"one store with an alias": {"one"},
	"one of two aliased":      {"", "one"},
	"both of two aliased":     {"one", "two"},
}

// TestGetMatchesDocstore checks the values Get reports against those docstore
// applies, for every mix of saved settings and each way stores share a name.
func TestGetMatchesDocstore(t *testing.T) {
	t.Parallel()
	for shape, aliases := range sharedNames {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			layout := testLayout(t)
			// A store with no alias cannot take a name in use, so it comes first.
			for _, alias := range aliases {
				newStore(t, layout, alias)
			}
			labels := []string{"acme", "one", "two"}
			for i := range 27 {
				var text strings.Builder
				n := i
				for _, label := range labels {
					if choice := n % 3; choice > 0 {
						fmt.Fprintf(&text, "stores: %s: readonly: %t\n", label, choice == 1)
						fmt.Fprintf(&text, "stores: %s: \"sync-ttl\": %q\n", label, []string{"", "0", label + "m"}[choice])
					}
					n /= 3
				}
				checkAgainstDocstore(t, layout, strings.NewReplacer("acmem", "1m", "onem", "2m", "twom", "3m").Replace(text.String()))
			}
		})
	}
}

// TestAuthorMatchesDocstore checks the author Get reports against the one
// docstore commits as.
func TestAuthorMatchesDocstore(t *testing.T) {
	t.Parallel()
	for shape, aliases := range sharedNames {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()
			layout := testLayout(t)
			for _, alias := range aliases {
				newStore(t, layout, alias)
			}
			for i := range 8 {
				text := "author: {name: \"Machine\", email: \"machine@example.com\"}\n"
				for bit, label := range []string{"acme", "one", "two"} {
					if i&(1<<bit) != 0 {
						text += fmt.Sprintf("stores: %s: author: {name: \"N %s\", email: \"%s@example.com\"}\n", label, label, label)
					}
				}
				checkAuthor(t, layout, text, fmt.Sprintf("doc-%d", i))
			}
		})
	}
}

func checkAuthor(t *testing.T, layout docstore.Layout, text, document string) {
	t.Helper()
	s, err := decode("config.cue", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{source: s}
	var registered []docstore.Store
	for _, st := range listStores(t, layout, cfg.Settings()) {
		registered = append(registered, st.Store)
	}
	for _, st := range registered {
		address := st.AddressName + ":" + document
		if _, err := openStores(t, layout, cfg.Settings()).CreateWithBody(context.Background(), address, []byte("# Test\n")); err != nil {
			t.Fatal(err)
		}
		git, err := gitcli.New(gitcli.Options{Env: gitEnv(layout)})
		if err != nil {
			t.Fatal(err)
		}
		out, err := git.Run(context.Background(), gitcli.Command{
			Dir:  filepath.Join(layout.Data, "stores", st.Key),
			Args: []string{"log", "-1", "--format=%an|%ae"},
		})
		if err != nil {
			t.Fatal(err)
		}
		saved := func(f Field) string {
			if v := cfg.Get(Key{Store: st.AddressName, Field: f}, registered); v != "" {
				return v
			}
			return cfg.Get(Key{Field: f}, nil)
		}
		if got, want := saved(AuthorName)+"|"+saved(AuthorEmail), strings.TrimSpace(string(out)); got != want {
			t.Errorf("author of %s = %q, docstore committed as %q, with\n%s", st.AddressName, got, want, text)
		}
	}
}

func checkAgainstDocstore(t *testing.T, layout docstore.Layout, text string) {
	t.Helper()
	s, err := decode("config.cue", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{source: s}
	listed := listStores(t, layout, cfg.Settings())
	var registered []docstore.Store
	for _, st := range listed {
		registered = append(registered, st.Store)
	}
	for _, st := range listed {
		names := []string{st.Store.AddressName}
		if st.Store.Alias != "" {
			names = append(names, st.Store.Alias)
		}
		for _, name := range names {
			readonly := cfg.Get(Key{Store: name, Field: ReadOnly}, registered)
			if (readonly == "true") != st.ReadOnly {
				t.Errorf("readonly of %s = %q, docstore applies %t, with\n%s", name, readonly, st.ReadOnly, text)
			}
			ttl := cfg.Get(Key{Store: name, Field: SyncTTL}, registered)
			if ttl == "" {
				ttl = defaultSyncTTL
			}
			if want := duration.Format(st.SyncTTL); ttl != want {
				t.Errorf("sync-ttl of %s = %q, docstore applies %s, with\n%s", name, ttl, want, text)
			}
		}
	}
}

func testLayout(t *testing.T) docstore.Layout {
	t.Helper()
	root := t.TempDir()
	dir := func(name string) string { return filepath.Join(root, name) }
	return docstore.Layout{Config: dir("config"), Data: dir("data"), State: dir("state"), Cache: dir("cache"), AgentRoot: dir("agents")}
}

// gitEnv is the environment of every git run against layout.
func gitEnv(layout docstore.Layout) gitcli.Env {
	return gitcli.Env{Environ: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + layout.Data}, LookPath: exec.LookPath}
}

func openStores(t *testing.T, layout docstore.Layout, settings docstore.Settings) *docstore.Stores {
	t.Helper()
	stores, err := docstore.New(docstore.Options{
		Layout: layout, Settings: settings, Host: "test", Git: gitEnv(layout),
	})
	if err != nil {
		t.Fatal(err)
	}
	return stores
}

func newStore(t *testing.T, layout docstore.Layout, alias string) {
	t.Helper()
	settings := docstore.Settings{Identity: gitcli.Identity{Name: "Test", Email: "test@example.com"}}
	if _, err := openStores(t, layout, settings).InitLocal(context.Background(), docstore.NewLocalStore{Name: "acme", Alias: alias}); err != nil {
		t.Fatal(err)
	}
}

func listStores(t *testing.T, layout docstore.Layout, settings docstore.Settings) []docstore.StoreStatus {
	t.Helper()
	listed, err := openStores(t, layout, settings).ListStores(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return listed
}
