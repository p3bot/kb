# kb

Guidance for AI agents working in this repository. `kb` is the p3bot agent knowledge base: a CLI over document stores, each one a git repository. All store behaviour is in `github.com/p3bot/x/doc/docstore`; this repository is the commands, the text they print, and kb's machine-local config.

## Commands

| Command | Behaviour |
| --- | --- |
| `kb`, `kb meta`, `kb lock`, `kb store`, `kb store config`, `kb config`, `kb help [<command>...]` | Help on stdout |
| `kb --version` | `kb version <version>`, from build info through `clikit/version` |
| `kb get <document> [<attachment>]` | The document's committed bytes, or the path of a copy of the attachment |
| `kb list [<store>:[<dir>]] [--recursive]` | Subdirectories, then documents by order key, as TSV. 25 rows by default |
| `kb search <terms>... [--store S]...` | The documents that hold every word, best first, as TSV. 10 rows by default |
| `kb meta get <document> [<field>] [--staged]` | Label-value pairs, or one field's exact value |
| `kb create <store>:<dir>/<name> [--meta <field>=<value>]...` | Checks out a document that does not exist yet and prints the path of its file |
| `kb create ... --file F\|-` | The same, checked in at once with that body, which cannot be empty. Prints as `checkin` does |
| `kb checkout <document>`, `kb store config checkout <store>` | Copies a document, or a store's `config.cue`, to edit and prints the path of the file |
| `kb checkout [--fields F]` | This machine's checkouts, oldest first, as TSV |
| `kb checkin <path>` | Commits a checkout and prints the address, or prints the path of its file when the checkout is kept |
| `kb discard <path>` | Drops a checkout and prints the address |
| `kb diff <path>` | Unified diff of a checkout against its base |
| `kb attach <path> <file> [--name N]` | Copies a file into a checkout and prints the markdown that links to it |
| `kb meta set <document> <field> <value>`, `kb meta unset <document> <field>` | Changes a text or enum field and prints the address. `unset` also clears a value of any type whose field the schema does not declare |
| `kb meta add\|remove <document> <field> <value>...` | Changes the items of a list or relation field in one commit and prints the address |
| `kb order <document> --before D\|--after D\|--first\|--last` | Changes where a document is listed in its directory and prints the address |
| `kb move <document> <store>:<dir>/<name>` | Renames a document or moves it within its store, and prints the new address |
| `kb delete <document> --force` | Deletes a document, prints the address it had, and names the documents that still link to it |
| `kb lock list [<store>] [--fields F]` | The locks of one store or of every store, oldest first, as TSV |
| `kb lock get <document>` | A document's lock as label-value pairs, with empty values when it is not locked |
| `kb lock release <document> --force` | Ends a lock at the user's request and prints the address |
| `kb store init <name> <repo> [--alias A]`, `kb store init <name> --local` | Creates a store and prints its name |
| `kb store register <repo> [--alias A]` | Adds an existing hosted store to this machine and prints its name |
| `kb store list [--fields F]`, `kb store get <store>` | The registered stores as TSV; one store as label-value pairs |
| `kb store alias <store> <alias>`, `kb store alias <store> --clear` | Changes the alias and prints the name that now addresses the store |
| `kb store forget <store> [--force]` | Removes a store from this machine and prints its name. A local store needs `--force` |
| `kb store config get <store>` | The store's `config.cue` at the head, valid or not |
| `kb sync [<store>...]`, `kb reindex` | Tries every store, or for `sync` those named. `sync` prints a row for each, ok or failed, as TSV; `reindex` the name of each rebuilt |
| `kb doctor` | The problems found as TSV, errors first. Exit 1 when one is an error, 0 for warnings alone, and `healthy:` when there are none |
| `kb config get [<key>]` | The saved value, or an empty line when none is saved; with no key, the config file as it is |
| `kb config set <key> <value>` | Saves a setting and prints its new value |
| `kb config unset <key>` | Removes a setting and prints the value that now applies |
| `kb skill` | The embedded `SKILL.md` |
| `kb skill install [<agent>...] [--local]` | Installs the skill for agents and prints the path of each file written |
| `kb skill list [--local]` | The installed copies and the agents that read each, as TSV |
| `kb skill uninstall [<agent>...] [--local]` | Removes the installed copies and prints what was removed or kept, as TSV |

The four document reads take `--refresh`. `list` and `search` take `--limit`, `--next`, and `--fields`.

Add a command in the change that builds it, never a stub, with its line in `internal/cli/SKILL.md`, unless Skill and help below exempts it, and two or three examples in its help. Command names, flags, exit codes, error codes, notice tokens, and text fields are a contract once released: additions are minor, removals and renames major.

## Layout

| Path | Contents |
| --- | --- |
| `cmd/kb` | Entry point. The only package outside `internal/`, since kb publishes no Go package |
| `internal/cli` | The Cobra tree, the error boundary (`app.execute`), docstore construction, tracing, and the embedded `SKILL.md`. One app and tree for each run, and no package-level flag state |
| `internal/config` | `config.cue`: keys, decoding, comment-preserving edits, the key a per-store setting is saved under, the saved settings a change of alias or a forget affects, and the mapping to `docstore.Settings` |
| `internal/render` | The text contract: field selection, label-value pairs, single values, times, page hints, and notices |
| `p3bot.cue` | The manifest p3bot installs kb from, read per version. Change it with kb's package path, directories, platforms, or minimum git version |
| `docs/` | Research on ref locking, lease clocks, rate limits, tokens, and commit ids, with harnesses that call live hosts. Each is its own Go module, so the checks below skip it |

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

- stdout carries only the data asked for; notices, hints, errors, and `--debug` (or `KB_DEBUG=1`) go to stderr. kb writes no ANSI, never prompts, and has no `--json`, `--quiet`, `--verbose`, `--color`, `--no-input`, `--config`, or `--dry-run`. `kb diff` previews a checkin, and a destructive command requires `--force`, so nothing needs a dry run
- A command returns a `reply` (stdout, notices, hints) and an error. The boundary prints the reply, then the notices, then the hints, then the error block, so a command that failed after it took effect returns both
- docstore can carry a result on an error with `fault.WithResult`. The command reads it with `resultOf`, which wraps `fault.Result`, and puts it in its `reply`, notices included. When a command returns no reply, the error block has a `Result:` line saying the result could not be shown, which is a bug in that command
- A listing is an `output.Table` whose selection comes from `render.Fields`, which makes it headerless TSV. Label-value output is `render.Pairs`, and one value, such as an address or a path, is `render.Value`. All three print a tab, CR, or LF in a value as a space, and any other control character as a visible escape. Content that must be exact is `render.Raw`, or `render.Lines` for the values of a field. Join a list with commas before it is rendered. Print times with `render.Time` and durations with `duration.Format`
- Print a store by its `AddressName`. When that is its alias, an address printed with it is not portable, so add `render.Aliased` for the stores of the addresses printed. `kb store list` and `kb store get` are the exception: they print the real name and the alias as separate fields and no document address, so they take no `aliased:` notice. Nor does `kb store forget`, since the alias is gone: its `removed:` notice gives the real name
- Print what docstore found of its hosts with `render.StoreNotices`, on success and on failure
- A document read gathers the notices of its docstore calls in a `reading` and ends with `reading.finish`, on success and on failure. It prints each store's notices once, adds `render.Aliased` for the stores in `reading.named`, and applies `--refresh`. A store counts only when it can affect what is printed: `reading.dependOnly` drops the failures of the others. Only the first call of a command syncs a store: read it again through `reading.settled`, as `reading.schema` does
- `create`, `checkout`, `checkin`, `discard`, `diff`, and `attach` use the same `reading`, always without `--refresh`. Name what a checkout edits with `reading.checkoutName`, which adds its store to `reading.named` and labels a config checkout `<store>:.config`
- `move`, `delete`, `order`, and the `meta` writes also use a `reading` without `--refresh`, and take their reply from `reading.wrote`, which reads `Written.Outcome`. A write that landed prints its address and `committed:` before its error; one that did not prints only the error, with docstore's result dropped by `withoutResult`
- `values` reads a metadata value of `-` from stdin, and refuses an empty value, except as an argument to `meta remove`, which can then remove an empty item that a list holds. Every document argument, order targets included, goes to docstore through `app.input`
- `kb lock` prints what the host says and takes no `--refresh`. Nothing it prints tells an agent to force-release: the text always leaves that to the user
- `checkedIn` is the one reply of every checkin, `create --file` included. It prints the path while the checkout is still there, which `checkoutKept` reads from docstore's `kept` detail or a usage error, and otherwise the address. `committed:` depends only on `CheckedIn.Commit`
- docstore reports a finished rebase once. Whatever command gets a `Rebase` prints `reading.rebased`, on failure too. Only `checkin` leaves the row conflicts to its error block
- An `INTERRUPTED` fix says to run the command again. A command whose rerun could be wrong sets `reply.interrupted` from what it did: `checkedIn` for a kept or ended checkout, `create` when docstore returned no result, `wrote` for a change that was committed or staged, and `lock release` for every failed release, since a rerun could end the lock of a new holder. `lock release` gives a transient error the same fix
- A checkout is named only by its path. `checkoutPath` refuses an address or an id, and resolves a relative path against the cwd, as `absolute` does for every file argument
- Name a document in output with `documentName`: its address, or its id when it has none, as a document never committed has. `meta get` prints the id as that document's `address` too
- `kb doctor` prints docstore's results unchanged and never re-classifies one. kb adds one check of its own: settings that cannot be loaded, from a `config.cue` that is not valid or a home directory that is not known, are a result, and no store is then checked, since the write probe could reach a store that the settings make read-only here
- The `kb skill` commands are thin calls into `x/skill`, and return its errors unchanged
- `rate_limit_wait:` is the one notice printed during a command, by `app.rateLimitWait` as docstore starts the wait, and never in a `reply`: a command that waits a minute in silence looks hung, and an agent may kill it. It is no `--debug` line, so it does not come from the trace
- A notice is `<token>: <message>`. Tokens are constants in `internal/render`; declare one in the change that first prints it

## Errors

- Return x's coded errors unchanged. Never declare a code that docstore, gitlock, gitcli, or githost owns; build an error of kb's own from the canonical codes of `clikit/fault`, with a message and a fix that names the next action
- An uncoded error is `INVALID_ARGUMENT` when it comes before the command's own code runs, since only the parser can have raised it, and `UNKNOWN` after
- Give a command its positionals with `arguments`, where a last one ending in `...` takes any number, and a required flag with Cobra's `MarkFlagRequired`. A command that needs `--force` checks its value itself, before it opens the stores, since `--force=false` counts as set. `kb store forget` checks after it opens them, since only a local store needs the flag. A missing one is `INPUT_REQUIRED`. `setup` refuses any flag given an empty value, so a command never sees one
- `vocabulary` in `internal/cli/docstore.go` holds the commands docstore names in its fixes. Set a template in the change that adds its command, and not before. kb's own text names a command through it too, or through `command` when docstore names no such command. Give `Expand` what the user or a store supplied as a `gitlock.Literal`, which quotes it for a shell, and only fixed text such as `<path>` as a `gitlock.Placeholder`
- A command that tries several stores prints one `<verb>_failed:` line for each that failed, with its code, reason, and fix, and returns `fault.Rollup`'s error. kb adds no roll-up rule
- Under `--refresh` a store served stale is a failure, whose error replaces the result, `NOT_FOUND`, `AMBIGUOUS`, and a refused field name, since only a fresh read settles those. Any other error stands. Wrap `errNoField` in a refusal that a stale schema could cause
- `withFix` gives an error another fix and keeps all else. Use it only when kb knows a better next action than x does

## Skill and help

- `internal/cli/SKILL.md` is the skill, written with `start get contexts:skill/writing`. `catalogue_test.go` fails when its Commands block and the tree differ, and when it, the README, the docstore vocabulary, or an example names a command or flag that does not exist
- The skill holds no deferred command and no pinned address. It does not repeat what a notice or a fix says when it is printed, and covers only what kb leaves unsaid or a fix that can mislead. Improve the printed text before adding a line here
- `kb --help` lists commands in sections, and every root command is added through `addSection`. Help, and the `Accepted:` line of an unknown command, keep the order commands are added in, so add them in the order they are used, not by name
- A command that only holds others comes from `group`, which marks it with the `helpOnly` annotation, so the skill needs no line for it. Nor does it need one for the `kb skill` commands, which manage the skill its reader already has

## Config

- The file is `config.cue` in kb's XDG config directory, beside docstore's `registry.cue`, which kb never reads or writes. Changes are serialised by `config.lock` in the state directory
- It is read from its syntax, never evaluated: plain concrete fields and comments only. Anything else is `CONFIG_INVALID`, and the file is left as it is
- An edit changes CUE's syntax tree and writes it with CUE's formatter, never the text by hand. A new setting is one appended declaration, because struct declarations merge. Deleting a field from the tree would drop its comments, so `without` puts them in its place. Every edit is decoded again, and refused unless it holds the settings it should and every comment. CUE's formatter can reorder comments inside one field, so their order is not checked
- A per-store setting is saved under `Store.AddressName`. Which saved keys apply to a store is docstore's rule, repeated in `target.go` because docstore does not report the key; `TestGetMatchesDocstore` compares the two
- `kb store alias` and `kb store forget` never change a saved setting. `affected.go` finds the keys their `settings:` notices name, one each, by the rules in `target.go`
- There is no key for the agent root, and kb stores no token. `docstore.DefaultLayout` and the environment docstore reads decide those

## Working directory

The cwd's git remote only orders the candidates of an ambiguous input. It is read with a time limit, only for an input that names no store, and a failure to read it is a `--debug` line. No store is ever chosen from the cwd.

## Dependencies

`github.com/p3bot/x`, Cobra with its pflag, and `cuelang.org/go` (parser, syntax tree, formatter, and literals only). A gap in x is fixed in x and released with a new tag.

## Conventions

- Pure Go, no cgo. Linux and macOS
- Design documents are in the design store at `p3doc:designs/kb/`, read and written with `kb`. A design whose behaviour x owns goes in `p3doc:designs/x/`
- MPL-2.0. Scoped Commits messages, with no `Co-Authored-By` trailers
- Do not commit, push, or tag without being asked
