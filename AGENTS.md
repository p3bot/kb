# kb

The p3bot agent knowledge base: a Go CLI over document stores, each a directory at the root of a git repository. All store behaviour is in `github.com/p3bot/x/doc/docstore`. This repository is the commands, the text they print, and kb's machine-local config.

## Layout

- `cmd/kb`: entry point, and the only package outside `internal/`, since kb publishes no Go package
- `internal/cli`: the Cobra tree, the error boundary (`app.execute`), docstore construction, and the embedded skill, `SKILL.md`
- `internal/config`: `config.cue`, the settings of the whole machine
- `internal/render`: the text contract, which is rendering, notices, and their tokens
- `p3bot.cue`: the manifest p3bot installs kb from, read per version
- `docs/github`, `docs/gitlab`, `docs/lease-clock-test`: research on ref locking, rate limits, tokens, and commit ids. The harnesses are Go modules of their own, which the checks below skip

Warning: do not run the harnesses unless asked. They act on live hosts with real credentials.

## Checks

There is no hosted CI. Run these from the repository root:

```bash
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off CGO_ENABLED=0 go test ./...
GOWORK=off go test -race ./...
GOWORK=off GOOS=darwin go vet ./...
GOWORK=off golangci-lint run
GOWORK=off go mod tidy
gofmt -l cmd internal
```

Warning: a write to a store is a commit, pushed at once when the store is hosted. To try a build, set `HOME` to a temporary directory, unset the `XDG_*_HOME` variables, and use a store made with `kb store init <name> --local`.

Tests never touch the real machine or the network. `internal/cli` tests drive `app.execute` with an injected `system` whose home is a temp directory; they run real git and a real docstore on local stores. `library.other` adds a store of another kind. For output that only a hosted store gives, such as that of a repository with several stores, set `system.openStores` to a stub of the `stores` interface.

## Contract

Command names, flags, exit codes, error codes, notice tokens, and text fields are a contract once released: additions are minor, removals and renames major.

- stdout carries only the data asked for. Notices, hints, errors, and `--debug` go to stderr
- kb writes no ANSI, never prompts, and has no `--json`, `--quiet`, `--verbose`, `--color`, `--no-input`, `--config`, or `--dry-run`. `kb diff` previews a checkin, and a destructive command requires `--force`, so nothing needs a dry run
- A command returns a `reply` and an error, and `app.execute` prints both. A command that failed after it took effect returns both
- Return x's coded errors unchanged. An error of kb's own takes a canonical code of `clikit/fault`, with a message and a fix that names the next action
- kb's text names a command through `vocabulary` or `command`, in `internal/cli/docstore.go`
- Printed text leaves to the user any step that ends another holder's lock or deletes the only copy of something
- No store is ever chosen from the cwd

## Changes that go together

- New command: add it in the change that builds it, never a stub, with two or three examples in its help and its line in `internal/cli/SKILL.md`. A command that only holds others comes from `group` and needs no line, nor do the `kb skill` commands
- Root command: add it through `addSection`. Help, and the `Accepted:` line of an unknown command, keep the order commands are added in, so add them in the order they are used, not by name
- Command that docstore's fixes name: set its template in `vocabulary` in the same change, and not before
- Notice token: declare it in `internal/render` in the change that first prints it
- Behaviour described in `README.md` or `docs/setup.md`: update them too. `catalogue_test.go` fails when `SKILL.md`, the README, the vocabulary, or an example names a command or flag that does not exist, or when the Commands block of `SKILL.md` and the tree differ. It does not read `docs/`
- kb's package path, directories, platforms, or minimum git version: update `p3bot.cue`

Write `SKILL.md` with `start get contexts:skill/writing`. It holds no deferred command and no pinned address. It does not repeat what a notice or a fix says when it is printed, and covers only what kb leaves unsaid or a fix that can mislead. Improve the printed text before adding a line to it.

## Conventions

- Pure Go, no cgo. Linux and macOS
- One app and command tree for each run, and no package-level flag state
- Direct dependencies are `github.com/p3bot/x`, Cobra with its pflag, and `cuelang.org/go` for its syntax packages only, never evaluation. A gap in x is fixed in x and released with a new tag
- Scoped Commits messages, with no `Co-Authored-By` trailers
- Do not commit, push, or tag without being asked

## Further reading

- `docs/output-and-errors.md`: before changing what a command prints, a notice, an error, or how arguments and flags are checked
- `docs/store-operations.md`: before changing a command that calls docstore
- `docs/configuration.md`: before changing `config.cue`, `kb config`, or `internal/config`
- `docs/setup.md`: what users are told about tokens, permissions, and choosing a repository
- `docs/github/ref-locking.md` and `docs/gitlab/ref-locking.md`: for how hosts behave under locks, rate limits, and token permissions
- Design documents are in the design store at `p3doc:designs/kb/`, read and written with `kb`. A design whose behaviour x owns goes in `p3doc:designs/x/`
