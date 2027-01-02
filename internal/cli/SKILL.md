---
name: kb
description: >-
  Shared designs, notes, standards, guides, and prompts in the kb knowledge
  base. Use when finding, reading, writing, or organising one, or the user
  mentions kb or a document store, or gives an address like store:designs/name
  — even if they only say "write this up as a design", "what does our standard
  say", or "save these notes".
---

# Documents in the agent knowledge base

- stdout is only the data asked for: text, a path, an address, or TSV with no header. stderr has `<token>: <message>` notices, hints, and the error block, whose `Fix:` is the next action. Read both
- Name a document by its address, such as `acme:designs/login`, or its full id. Only `get`, `meta get`, `lock get`, and `checkout` also take a unique fragment of the path
- `kb list` finds by address or full id, `kb search` by content. A filter with a store looks at one level, like a path; one without a store, such as `login`, finds part of a name at every level of every store
- To list a directory, end it in `/`: `acme:designs/`. Without it, `acme:designs` also matches `acme:designs-old/`
- A move changes a document's address and never its id. In a reference kept outside the store, such as a ticket, save the id, which `kb meta get <document> id` prints
- If `resolved:` shows another address than a saved one, the saved address no longer names that document. Tell the user; the text may not be the one meant
- Checkouts are under `~/.agents/p3bot`. If an edit there is refused, ask the user to allow that directory for you. Never copy the file elsewhere to edit it

## Commands

```
kb store list [--fields name,backend,repo,alias,last_sync,kind,directory]
kb store get <store>
kb list [<filter>] [--tree] [--limit 25] [--next <token>] [--fields address,title,status] [--refresh]
kb search <terms>... [--store <store>]... [--limit 10] [--next <token>] [--fields address,title] [--refresh]
kb get <document> [<attachment>] [--refresh] # an attachment prints the path of a copy
kb meta get <document> [<field>] [--staged] [--refresh]

kb create <store>:<dir>/<name> [--file <file>|-] [--meta <field>=<value>]... # prints the path to edit; with --file, saved at once
kb checkout <document> # prints the path to edit
kb checkout [--fields address,id,state,age,path] # this machine's checkouts
kb diff <path>
kb attach <path> <file> [--name <name.ext>] # prints the markdown link to add
kb checkin <path>
kb discard <path>

kb meta set <document> <field> <value>|- # text and enum fields; - reads stdin
kb meta unset <document> <field>
kb meta add <document> <field> <value>... # list and relation fields; a,b is two items
kb meta remove <document> <field> <value>...
kb order <document> --before <document>|--after <document>|--first|--last
kb move <document> <store>:<dir>/<name> # renames too; same store only
kb delete <document> --force # only when the user asks

kb lock list [<store>] [--fields address,holder,host,age]
kb lock get <document>
kb lock release <document> --force # only when the user asks

kb store register <repo> [--alias <store>=<alias>]... # adds every store of the repository
kb store init <name> --local
kb store init <name> <repo> <dir> [--alias <alias>] # pushes a commit; only when the user asks
kb store alias <store> <alias>|--clear
kb store forget <store> [--force] # --force deletes a local store's only copy; only when the user asks
kb store reclone <store> # replaces a damaged clone, when a fix says to
kb store config get <store>
kb store config checkout <store> # policy and fields; save with kb checkin <path>

kb sync [<store>...]
kb reindex
kb doctor # level, code, subject, problem, fix
kb config get [<key>]
kb config set <key> <value>
kb config unset <key>
```

`<repo>` is `github.com/<owner>/<repo>`.

## Editing

- Edit only files under a path that `kb checkout`, `kb create`, or `kb store config checkout` printed. Never write in a store's clone
- End every checkout with `kb checkin <path>` or `kb discard <path>`: its lock never expires. After context compaction, bare `kb checkout` finds the path again
- Never check in or discard a checkout this session was not given, whatever its age or state. Report it to the user
- Do not rename the document's file in a checkout unless a fix says to; use `kb move`
- If your checkout is listed as `missing`, run `kb diff <path>` and follow its fix. A discard deletes every file still in the directory
- Add an attachment with `kb attach`. Replace or remove one by overwriting or deleting its file in the checkout, then correct the links by hand
- Change metadata only with `kb meta` and `kb order`. While the document is checked out on this machine the change is staged, and the checkin commits it
- `kb store config get <store>` lists the metadata fields a store defines, with their allowed values
- A new document has no address until its checkin. In `kb meta` and `kb order`, name it by the id from the `new:` notice
- If a write prints nothing for a couple of minutes, leave it to finish: kb is trying again behind other writers. Do not kill it or run it again

## Workflows

find: `kb store list` -> `kb list <store>:` | `kb list <part of a name>` | `kb search <terms>` -> `kb get <document>`
edit: `kb checkout <document>` -> edit the file -> `kb meta set <document> <field> <value>` if its metadata changes -> `kb diff <path>` -> `kb checkin <path>`
create: `kb create <store>:<dir>/<name> [--meta <field>=<value>]...` -> write the file -> `kb checkin <path>`
create from finished text: `kb create <store>:<dir>/<name> --file <file> [--meta <field>=<value>]...`
recover: `kb checkout` -> the row this session made -> `kb diff <path>` -> `kb checkin <path>` or `kb discard <path>`
set up: `kb store register <repo>` -> `kb doctor` -> follow each fix
