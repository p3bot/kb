package cli

import (
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/p3bot/x/doc/docstore"
	"github.com/p3bot/x/git/githost"
	"github.com/p3bot/x/git/gitlock"

	"github.com/p3bot/kb/internal/config"
)

// vocabulary is the kb commands that docstore names in the fix of an error. Only
// a command that exists may be in it.
func vocabulary() docstore.Vocabulary {
	return docstore.Vocabulary{
		ConfigSet: gitlock.Template{Words: []string{"kb", "config", "set"}},
	}
}

func configFile(l docstore.Layout) config.File {
	return config.File{
		Path: filepath.Join(l.Config, "config.cue"),
		Lock: filepath.Join(l.State, "config.lock"),
	}
}

// open returns the stores of l under the settings of cfg.
func (a *app) open(l docstore.Layout, cfg config.Config) (stores, error) {
	settings := cfg.Settings()
	settings.Vocabulary = vocabulary()
	host, err := a.sys.hostname()
	if err != nil {
		// docstore refuses an operation that needs the name.
		a.log.Debug("the host name is unknown", "error", err)
	}
	return a.sys.openStores(docstore.Options{
		Layout:   l,
		Settings: settings,
		Git:      a.sys.host.GitEnv(),
		GitHost:  a.sys.host,
		Trace:    a.trace(),
		Host:     host,
		PID:      a.sys.pid,
	})
}

// trace returns the hook that logs every git run and host request, lock writes
// included, or nil without --debug. x has redacted the credentials in an event.
func (a *app) trace() githost.Trace {
	if !a.debug {
		return nil
	}
	return func(e githost.Event) {
		attrs := []any{slog.Duration("duration", e.Duration)}
		if e.Git != nil {
			attrs = append(attrs,
				slog.String("args", strings.Join(e.Git.Args, " ")),
				slog.String("dir", e.Git.Dir),
				slog.Int("exit", e.Git.ExitCode))
		}
		a.log.Debug(e.Name, attrs...)
	}
}
