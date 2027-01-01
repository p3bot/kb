# Configuration

The rules behind `kb config` and `internal/config`. `kb config --help` lists the keys.

## Where settings are

- kb's file is `config.cue` in the `kb` XDG config directory, and holds the settings of the whole machine alone. Changes are serialised by `config.lock` in the `kb` state directory. Nothing of kb's own is in a `docstore` directory: those, and `~/.agents/p3bot/docstore`, are docstore's, shared with every tool that uses it
- The settings of a store are in docstore's registry, for every tool. `kb config` reads and saves `stores.<name>.<setting>` with `ReadSettings` and `ChangeSettings`, for a registered store of any kind. A `stores` field in `config.cue` is `CONFIG_INVALID`
- There is no key for the agent root, and kb stores no token. `docstore.DefaultLayout` and the environment docstore reads decide those

## Reading and editing config.cue

- It is read from its syntax, never evaluated: plain concrete fields and comments only. Anything else is `CONFIG_INVALID`, and the file is left as it is
- An edit changes CUE's syntax tree and writes it with CUE's formatter, never the text by hand
- A new setting is one appended declaration, because struct declarations merge
- Deleting a field from the tree would drop its comments, so `without` puts them in its place
- Every edit is decoded again, and refused unless it holds the settings it should and every comment. CUE's formatter can reorder comments inside one field, so their order is not checked
