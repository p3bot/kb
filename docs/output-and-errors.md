# Output and errors

How a command builds what it prints. The identifiers are in `internal/cli` and `internal/render`. `docs/store-operations.md` has the rules for what docstore reports.

## The reply

- A command returns a `reply` (stdout, notices, hints) and an error. The boundary prints the reply, then the notices, then the hints, then the error block
- docstore can carry a result on an error with `fault.WithResult`. The command reads it with `resultOf`, which wraps `fault.Result`, and puts it in its `reply`, notices included. When a command returns no reply, the error block has a `Result:` line saying the result could not be shown, which is a bug in that command
- `KB_DEBUG=1` is `--debug`

## Rendering

- A listing is an `output.Table` whose selection comes from `render.Fields`, which makes it headerless TSV. Label-value output is `render.Pairs`, and one value, such as an address or a path, is `render.Value`. All three print a tab, CR, or LF in a value as a space, and any other control character as a visible escape
- Content that must be exact is `render.Raw`, or `render.Lines` for the values of a field
- Join a list with commas before it is rendered. Print times with `render.Time` and durations with `duration.Format`
- Name a document with `documentName`: its address, or its id when it has none, as a document never committed has. `meta get` prints the id as that document's `address` too
- Print a store by its `AddressName`. When that is its alias, an address printed with it is not portable, so add `render.Aliased` for the stores of the addresses printed. The name of a store in `kb list` is its address too, so it counts as one. `kb store list` and `kb store get` are the exception: they print the real name and the alias as separate fields and no document address, so they take no `aliased:` notice. Nor does `kb store forget`, since the alias is gone: its `removed:` notice gives the real name

## Notices

- A notice is `<token>: <message>`. One that quotes an error with its code and fix takes them from `render.Reason`. Tokens are constants in `internal/render`
- `rate_limit_wait:` is the one notice printed during a command, by `app.rateLimitWait` as docstore starts the wait, and never in a `reply`: a command that waits a minute in silence looks hung, and an agent may kill it. It is no `--debug` line, so it does not come from the trace

## Errors

- Never declare a code that docstore, gitlock, gitcli, or githost owns
- An uncoded error is `INVALID_ARGUMENT` when it comes before the command's own code runs, since only the parser can have raised it, and `UNKNOWN` after
- `withFix` gives an error another fix and keeps all else. Use it only when kb knows a better next action than x does
- The `kb skill` commands are thin calls into `x/skill`, and return its errors unchanged

## Commands named in text

- `vocabulary` holds the commands docstore names in its fixes. kb's own text names a command through it too, or through `command` when docstore names no such command
- Give `Expand` what the user or a store supplied as a `gitlock.Literal`, which quotes it for a shell, and only fixed text such as `<path>` as a `gitlock.Placeholder`

## Arguments and flags

- Give a command its positionals with `arguments`, where a last one ending in `...` takes any number, and a required flag with Cobra's `MarkFlagRequired`. A missing one is `INPUT_REQUIRED`
- A command that needs `--force` checks its value itself, before it opens the stores, since `--force=false` counts as set. `kb store forget` checks after it opens them, since only a local store needs the flag. A missing `--force` is `INPUT_REQUIRED` too
- `setup` refuses any flag given an empty value, so a command never sees one
- `values` reads a metadata value of `-` from stdin, and refuses an empty value, except as an argument to `meta remove`, which can then remove an empty item that a list holds
- A checkout is named only by its path. `checkoutPath` refuses an address or an id, and resolves a relative path against the cwd, as `absolute` does for every file argument
