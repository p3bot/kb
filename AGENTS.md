# kb

Guidance for AI agents working in this repository. `kb` is the p3bot agent knowledge base: a CLI over document stores, each one a git repository. All store behaviour is in `github.com/p3bot/x/doc/docstore`; this repository is the commands, the text they print, and kb's machine-local config.

## Commands

| Command | Behaviour |
| --- | --- |
| `kb`, `kb store`, `kb store config`, `kb config`, `kb help [<command>...]` | Help on stdout |
| `kb --version` | `kb version <version>`, from build info through `clikit/version` |
| `kb store init <repo> [--name N] [--alias A]`, `kb store init --local <name>` | Creates a store and prints its name |
| `kb store register <repo> [--alias A]` | Adds an existing hosted store to this machine and prints its name |
| `kb store list [--fields F]`, `kb store get <store>` | The registered stores as TSV; one store as label-value pairs |
| `kb store alias <store> <alias>`, `kb store alias <store> --clear` | Changes the alias and prints the name that now addresses the store |
| `kb store forget <store> [--force]` | Removes a store from this machine and prints its name. A local store needs `--force` |
| `kb store config get <store>` | The store's `config.cue` at the head, valid or not |
| `kb sync [<store>...]`, `kb reindex` | Tries every store, prints a row for each synced or failed, or the name of each rebuilt |
| `kb config get [<key>]` | The saved value, or an empty line when none is saved; with no key, the config file as it is |
| `kb config set <key> <value>` | Saves a setting and prints its new value |
| `kb config unset <key>` | Removes a setting and prints the value that now applies |

Add a command in the change that builds it, never a stub. Command names, flags, exit codes, error codes, notice tokens, and text fields are a contract once released: additions are minor, removals and renames major.

## Layout

| Path | Contents |
| --- | --- |
| `cmd/kb` | Entry point. The only package outside `internal/`, since kb publishes no Go package |
| `internal/cli` | The Cobra tree, the error boundary (`app.execute`), docstore construction, and tracing. One app and tree for each run, and no package-level flag state |
| `internal/config` | `config.cue`: keys, decoding, comment-preserving edits, the key a per-store setting is saved under, the saved settings a change of alias or a forget affects, and the mapping to `docstore.Settings` |
| `internal/render` | The text contract: field selection, label-value pairs, single values, times, page hints, and notices |
| `docs/` | Research on ref locking, with harnesses that are their own Go modules |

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

Tests never touch the real machine or the network. `internal/cli` tests drive `app.execute` with an injected `system` whose home is a temp directory; they run real git and a real docstore on local stores. For output that only a hosted store gives, set `system.openStores` to a stub of the `stores` interface.

## Output

- stdout carries only the data asked for; notices, page hints, errors, and `--debug` go to stderr. kb writes no ANSI, never prompts, and has no `--json`, `--quiet`, `--verbose`, `--color`, `--no-input`, `--config`, or `--dry-run`. `kb diff` previews a checkin, and a destructive command requires `--force`, so nothing needs a dry run
- A command returns a `reply` (stdout, notices, hint) and an error. The boundary prints the reply, then the notices, then the error block, so a command that failed after it took effect returns both
- docstore can carry a result on an error with `fault.WithResult`. The command reads it with `resultOf`, which wraps `fault.Result`, and puts it in its `reply`, notices included. When a command returns no reply, the error block has a `Result:` line saying the result could not be shown, which is a bug in that command
- A listing is an `output.Table` whose selection comes from `render.Fields`, which makes it headerless TSV. Label-value output is `render.Pairs`. Both print a tab, CR, or LF in a value as a space, and any other control character as a visible escape. Join a list with commas before it is rendered. Print times with `render.Time` and durations with `duration.Format`
- Print a store by its `AddressName`. When that is its alias, an address printed with it is not portable, so add `render.Aliased` for the stores of the addresses printed. `kb store list` and `kb store get` are the exception: they print the real name and the alias as separate fields and no document address, so they take no `aliased:` notice. Nor does `kb store forget`, since the alias is gone: its `removed:` notice gives the real name
- Print what docstore found of its hosts with `render.StoreNotices`, on success and on failure
- A notice is `<token>: <message>`. Tokens are constants in `internal/render`; declare one in the change that first prints it

## Errors

- Return x's coded errors unchanged. Never declare a code that docstore, gitlock, gitcli, or githost owns; build an error of kb's own from the canonical codes of `clikit/fault`, with a message and a fix that names the next action
- An uncoded error is `INVALID_ARGUMENT` when it comes before the command's own code runs, since only the parser can have raised it, and `UNKNOWN` after
- Give a command its positionals with `arguments`, and a required flag with Cobra's `MarkFlagRequired`. A missing one is `INPUT_REQUIRED`. `setup` refuses any flag given an empty value, so a command never sees one
- `vocabulary` in `internal/cli/docstore.go` holds the commands docstore names in its fixes. Set a template in the change that adds its command, and not before
- A command that tries several stores prints one `<verb>_failed:` line for each that failed, with its code, reason, and fix, and returns `fault.Rollup`'s error. kb adds no roll-up rule

## Config

- The file is `config.cue` in kb's XDG config directory, beside docstore's `registry.cue`, which kb never reads or writes. Changes are serialised by `config.lock` in the state directory
- It is read from its syntax, never evaluated: plain concrete fields and comments only. Anything else is `CONFIG_INVALID`, and the file is left as it is
- An edit changes CUE's syntax tree and writes it with CUE's formatter, never the text by hand. A new setting is one appended declaration, because struct declarations merge. Deleting a field from the tree would drop its comments, so `without` puts them in its place. Every edit is decoded again, and refused unless it holds the settings it should and every comment. CUE's formatter can reorder comments inside one field, so their order is not checked
- A per-store setting is saved under `Store.AddressName`. Which saved keys apply to a store is docstore's rule, repeated in `target.go` because docstore does not report the key; `TestGetMatchesDocstore` compares the two
- `kb store alias` and `kb store forget` never change a saved setting. `affected.go` finds the keys their one `settings:` notice names, by the rules in `target.go`
- There is no key for the agent root, and kb stores no token. `docstore.DefaultLayout` and the environment docstore reads decide those

## Dependencies

`github.com/p3bot/x`, Cobra with its pflag, and `cuelang.org/go` (parser, syntax tree, formatter, and literals only). A gap in x is fixed in x and released with a new tag.

## Conventions

- Pure Go, no cgo. Linux and macOS
- MPL-2.0. Scoped Commits messages, with no `Co-Authored-By` trailers
- Do not commit, push, or tag without being asked
