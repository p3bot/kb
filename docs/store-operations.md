# Store operations

How kb's commands call docstore and report what it found. The identifiers are in `internal/cli`. `docs/output-and-errors.md` has the rules for replies, rendering, and errors.

## Inputs and kinds

- Every document argument, order targets included, goes to docstore through `app.input`
- The cwd's git remote only orders the candidates of an ambiguous input. It is read with a time limit, only for an input that names no store, and a failure to read it is a `--debug` line
- kb passes docstore its kind from `documentKind`. A command that names no store covers the stores of that kind, and passes over the others with no notice. docstore does so for a list and a search. Where kb goes through the stores itself it uses `ownStores`, or a `coverage` with `ownKind`. A store whose kind cannot be read is among them. A lookup that names no store covers every kind, since its text can be an id of another
- kb passes the filter of `kb list` to docstore as it was typed, and `filterCoverage` says which stores it covers. One with a store covers that store alone. One with the shape of an id makes docstore read the stores of every kind, so the count of a failed `--refresh` is of them all, and `--fields` still accepts only the fields of kb's own kind. Any other covers the stores of kb's own kind
- A document or store of another kind is docstore's `WRONG_KIND`, message and all. `kindTools` holds the tools it names. `otherTool` gives a command that was given a ticket the fix `run tk get <id>`; the lock commands, and those that take the path of a checkout, keep docstore's fix

## What was found of the stores

Print it with `render.StoreNotices`, on success and on failure. A store that an answer left out has a `left_out:` notice, and is never told as one read from its clone or not synced, also under `--refresh`.

A command on documents gathers the notices of its docstore calls in a `reading` and ends with `reading.finish`, on success and on failure. It prints each store's notices once, adds `render.Aliased` for the stores in `reading.named`, and applies `--refresh`.

- A store counts only when it can affect what is printed: `reading.dependOnly` drops the failures of the others
- Only the first call of a command syncs a store: read it again through `reading.settled`, as `reading.schema` does
- Only the document reads take `--refresh`: `list`, `search`, `get`, and `meta get`. They open the stores with `openRefreshable`, which takes the `coverage` that a failed refresh is counted over. `create`, `checkout`, `checkin`, `discard`, `diff`, `attach`, `move`, `delete`, `order`, the `meta` writes, and the lock commands use the same `reading`, from `openReading`, always without it
- Under `--refresh` a store served stale is a failure, whose error replaces the result, `NOT_FOUND`, `AMBIGUOUS`, and a refused field name, since only a fresh read settles those. Any other error stands. Wrap `errNoField` in a refusal that a stale schema could cause

## Writes and checkouts

- `move`, `delete`, `order`, and the `meta` writes take their reply from `reading.wrote`, which reads `Written.Outcome`. A write that landed prints its address and `committed:` before its error; one that did not prints only the error, with docstore's result dropped by `withoutResult`
- Name what a checkout edits with `reading.checkoutName`, which adds its store to `reading.named` and labels a config checkout `<store>:.config`
- `checkedIn` is the one reply of every checkin, `create --file` included. It prints the path while the checkout is still there, which `checkoutKept` reads from docstore's `kept` detail or a usage error, and otherwise the address. `committed:` depends only on `CheckedIn.Commit`
- docstore reports a finished rebase once. Whatever command gets a `Rebase` prints `reading.rebased`, on failure too. Only `checkin` leaves the row conflicts to its error block

## Interrupts

An `INTERRUPTED` fix says to run the command again. A command whose rerun could be wrong sets `reply.interrupted` from what it did:

- `checkedIn` for a kept or ended checkout
- `create` when docstore returned no result
- `wrote` for a change that was committed or staged
- `lock release` for every failed release, since a rerun could end the lock of a new holder. It gives a transient error the same fix

## Locks

`kb lock` prints what the host says and takes no `--refresh`. Nothing it prints tells an agent to force-release: the text always leaves that to the user.

## Commands that try several stores

- `kb store register`, `sync`, and `reindex` make an `attempt` for each store, and `rollUp` the `<verb>_failed:` lines and the error. `kb lock list` with no store does the same
- There is one `<verb>_failed:` line for each store that failed, with its code, reason, and fix, and the command returns `fault.Rollup`'s error. kb adds no roll-up rule
- An item that is not registered has a `label` in place of a store. In a `RegisterOutcome` look at `Err` first: a registered store with one is not `Existing`
- Only `kb sync` names the directories that hold an unregistered store. One can be a copy of a registered store, so the text is of the directory, never says that the store is missing, and leaves what to do to the user

## Doctor

- `kb doctor` prints docstore's results unchanged and never re-classifies one
- kb adds one check of its own. A `config.cue` of kb's that is not valid is an error, and every store is still checked under the default settings, with a `CHECK_INCOMPLETE` warning that says so: what makes a store read-only here is in docstore's registry, so the write probe cannot reach one
- When the home directory is not known there is no store to check, and the warning says that
