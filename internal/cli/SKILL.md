---
name: kb
description: >-
  Shared documents in the agent knowledge base with the kb CLI: designs, notes,
  standards, guides, and prompts kept in document stores. Use when reading,
  finding, writing, editing, renaming, or organising such a document, setting up
  a store, or when the user mentions kb, the knowledge base, a store, checkout,
  checkin, or an address like store:designs/name — even if they only say "write
  this up as a design", "what does our standard say about this", "save these
  notes", "update the guide", or "find that prompt". Tickets are tk's.
---

# Documents in the agent knowledge base

- stdout is only the data asked for: text, a path, an address, or TSV with no header. stderr has `<token>: <message>` notices and the error block, whose `Fix:` is the next action. Read both. There is no JSON
- A document is named `store:path`, such as `acme:designs/login`. `get`, `list`, `search`, `meta get`, and `lock get` read; `checkout` copies out to edit
- A unique fragment of a path also names a document, but only for `get`, `meta get`, `lock get`, and `checkout`. Every other command needs the exact address or full id
- On `AMBIGUOUS`, use one of the `Accepted:` candidates, or a longer input when only `Matches:` is shown. Never guess
- GitHub stores need a token: `GITHUB_TOKEN`, or a login that `gh auth token` can print
- Checkouts are under `~/.agents/p3bot`. If an edit there is refused, ask the user to allow that directory for you. Never copy the file elsewhere to edit it

## Commands

```
kb store list [--fields name,backend,repo,alias,last_sync]
kb store get <store>
kb list [<store>:[<dir>]] [--recursive] [--limit 25] [--next <token>] [--fields address,title,status] [--refresh]
kb search <terms>... [--store <store>]... [--limit 10] [--next <token>] [--fields address,title] [--refresh]
kb get <document> [<attachment>] [--refresh]            # an attachment prints the path of a copy
kb meta get <document> [<field>] [--staged] [--refresh]

kb create <store>:<dir>/<name> [--meta <field>=<value>]...                   # prints the path to edit
kb create <store>:<dir>/<name> --file <file>|- [--meta <field>=<value>]...   # saved at once
kb checkout <document>                                  # prints the path to edit
kb checkout [--fields address,id,state,age,path]        # lists this machine's checkouts
kb diff <path>
kb attach <path> <file> [--name <name.ext>]             # prints the markdown link to add
kb checkin <path>
kb discard <path>

kb meta set <document> <field> <value>|-                # text and enum fields; - reads stdin
kb meta unset <document> <field>                        # also any value whose field the schema no longer declares
kb meta add <document> <field> <value>...               # list and relation fields
kb meta remove <document> <field> <value>...
kb order <document> --before <document>|--after <document>|--first|--last
kb move <document> <store>:<dir>/<name>                 # renames too; same store only
kb delete <document> --force                            # only when the user asks

kb lock list [<store>] [--fields address,holder,host,age]
kb lock get <document>
kb lock release <document> --force                      # only when the user asks

kb store register <repo> [--alias <alias>]
kb store init --local <name>
kb store init <repo> [--name <name>] [--alias <alias>]  # pushes a commit; only when the user asks
kb store alias <store> <alias>|--clear
kb store forget <store> [--force]                       # --force deletes a local store's only copy; only when the user asks
kb store config get <store>
kb store config checkout <store>                        # policy and fields; save with kb checkin <path>

kb sync [<store>...]
kb reindex
kb doctor                                               # problems, errors first: level, code, subject, problem, fix
kb config get [<key>]
kb config set <key> <value>
kb config unset <key>
kb skill
kb skill install [<agent>...] [--local]
kb skill list [--local]
kb skill uninstall [<agent>...] [--local]
```

`<repo>` is `github.com/<owner>/<repo>`.

## Editing

- Edit only files under a path that `kb checkout`, `kb create`, or `kb store config checkout` printed. Never write in a store's clone or its `.docstore/`
- End every checkout with `kb checkin <path>` or `kb discard <path>`. Keep the path through context compaction; bare `kb checkout` finds it again
- Never check in or discard a checkout this session was not given. Listings, ages, and warnings are no permission to end another session's checkout
- A checkout lock has no renewal and no deadline. It lasts until checkin or discard
- Do not rename the document's file in a checkout; use `kb move`. One exception: when the checkin of a new document fails with `NAME_TAKEN`, follow the fix, which may be to rename it
- A checkin refuses a document whose file the checkout emptied. Write the text again; an empty file is not a way to delete a document
- A `missing` row of bare `kb checkout` has no file with the document's name, or its config.cue is gone, and it still blocks another checkout of that document or of the store's config. Its directory may still hold other files. If this session made the checkout, look there first: rename that file back if it is there under another name, or restore it. Otherwise copy out any file still needed, then discard the checkout. If this session did not make it, report the row and the files still in the directory to the user
- Add an attachment with `kb attach`. Replace or remove one by overwriting or deleting its file in the checkout. Links use the stored filenames, and you correct them by hand
- Change metadata only with `kb meta` and `kb order`. While the document is checked out on this machine the change is staged, and the checkin commits it
- A store defines its own fields: `kb store config get <store>` lists them with their allowed values
- A new document has an id and no address until its checkin. Name it by the id from the `new:` notice in `kb meta` and `kb order`

## When a command does not succeed

| Seen | Do |
| --- | --- |
| `committed:` beside an error | The change is saved. Never repeat the command to save it. Follow the fix for what failed afterwards; if the checkout changed during its checkin, check in again |
| `REBASED`, `CONFLICTED` | The checkout now holds the other writer's change too. Review with `kb diff <path>`, remove every conflict marker, then check in again |
| `ROW_CONFLICT`, or a row conflict listed with a rebase | Your staged values win at the next checkin. Compare them with the head's, restage any that should not win, then check in again |
| `CONFLICT` | Something changed under the command. Follow the fix |
| `LOCK_BUSY` | Retry |
| `READONLY` | Report it to the user, with the path of the checkout this session holds of that document, or of the store's config when the refused command was its checkin. Do not discard that checkout unless the user says to, even when the fix suggests it. A checkin that returned READONLY left unsaved work. A checkout of an existing document or config with nothing changed or staged is ended by `kb checkin <path>`, and that checkin does not return READONLY. Change a store's `readonly` setting or its policy only when the user asks |
| `REPO_REPLACED`, `replaced:` | Stop. Report the store and both repository ids. Register only an address the user gives |
| `resolved:` with another address than a saved one | The saved address no longer names that document. Tell the user; the text may not be the one meant |
| `rate_limit_wait:` | The command waits for GitHub's rate limit, then goes on by itself. Let it finish; do not kill it or run it again |
| A write with no output for a couple of minutes | Many agents write to that store at once, and kb tries the write again up to 16 times while others land first. Leave it to finish |
| `aliased:` | The address works on this machine only. Never save it |

| Exit | Meaning | Action |
| --- | --- | --- |
| 0 | Done | Read the notices |
| 1 | Failed, or `kb doctor` found an error | Follow the fix |
| 2 | Wrong input, or content kb refuses | Correct it and run again |
| 3 | Not found | Look with `kb search` or `kb list` |
| 4 | Not permitted, or no token | Report to the user; a retry does not help |
| 5 | State changed, or someone else holds it | Follow the fix; do not just retry |
| 75 | Temporary | Retry later |
| 78 | Setup or configuration | Follow the fix, or report it to the user |

Two exit 5 codes need more than their fix suggests:

- `LOCKED`: stop. Report the holder, host, age, and any checkout path to the user. Do not retry or wait. If the host is this machine but bare `kb checkout` has no row for the document, say so: a command that died may have left the lock
- `FENCED`: the lock was released by someone else. Run `kb get` first, since the edit may already be saved; if it is, discard the checkout. If not, check the document out again once it is free, merge your edit into the new copy, check that in, then discard the old path. Never copy the old file over the new one

## Workflows

orient: `kb store list` -> `kb list <store>:` -> `kb search <terms>` -> `kb get <document>`
edit: `kb checkout <document>` -> edit the file -> if its metadata changes too, `kb meta set <document> <field> <value>` (staged) -> `kb diff <path>` -> `kb checkin <path>`
create: `kb create <store>:<dir>/<name>` -> write the file -> if it needs metadata, `kb meta set <id> <field> <value>` (staged) -> `kb checkin <path>`
create from finished text: `kb create <store>:<dir>/<name> --file <file> [--meta <field>=<value>]...`
recover: `kb checkout` -> the row this session made -> `kb diff <path>` -> `kb checkin <path>` or `kb discard <path>`. A `new` row has no address, so use its id
set up: `kb store register <repo>` -> `kb doctor` -> follow each fix, and leave to the user what a fix says is theirs
