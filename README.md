# kb

`kb` is a knowledge base for AI agents: designs, notes, standards, guides, and
prompts, kept as markdown in git repositories. An agent finds and reads documents
by address, checks one out to edit it, and checks it back in. Locks and checks
against the latest version keep two agents, or two machines, from overwriting each
other.

A store is a directory at the root of a git repository, which is on GitHub or on one
machine only. Whoever creates a store on GitHub chooses its directory. Everything kb
keeps is there, and kb never touches the rest of the repository. One GitHub
repository can hold several stores.

Each store holds one kind of text. kb works with documents, and other p3bot tools
keep tickets and scripts the same way. The tools share one list of stores on a
machine, so a store that one of them adds is known to all. kb can manage a store of
any kind and link to what is in it, but reads and changes documents alone.

## Install

kb runs on Linux and macOS. It needs git 2.31 or later, and Go to install it:

```bash
go install github.com/p3bot/kb/cmd/kb@latest
```

Then teach your agents to use it:

```bash
kb skill install
```

The skill is a copy, so run that command again after you update kb.

## Set up

### A GitHub token

kb uses `GITHUB_TOKEN`, or the login of the GitHub CLI (`gh auth login`) when that
is not set. It never stores a token.

A fine-grained token needs access to the store's repository, with the repository
permission Contents set to read and write. Read alone is enough for a store that
you only read, which you set read-only on this machine once you have added it, as
under [Settings for one store](#settings-for-one-store).

### Your agent's permissions

Agents edit checked-out documents in `~/.agents/p3bot`, outside the project they
work in. Allow each of your agents to read and edit that directory. In Claude
Code, for example, add it to `~/.claude/settings.json`:

```json
{
  "permissions": {
    "additionalDirectories": ["~/.agents/p3bot"]
  }
}
```

kb cannot check this for you: `kb doctor` checks only that kb itself can write
there.

### Your name on commits

Every save is a commit. Its author comes from your global git config, unless you
set another for kb:

```bash
kb config set author.name "Ada Lovelace"
kb config set author.email ada@example.com
```

### Proxies and certificates

`HTTPS_PROXY`, `NO_PROXY`, and `SSL_CERT_FILE` are the only network settings that
kb reads. Proxy and CA settings in your git config are ignored, and `kb doctor`
points out those that would have mattered.

## Before you choose a repository

A repository of its own is the simplest home for a store. A repository can also hold
several stores, such as one of documents and one of tickets, each in a directory of
its own. They share its access rules, its history, and its branch, so:

- Anyone who can push to one of the stores can push to them all. Scripts that agents
  run are safer in a repository of their own, since anyone who can push a document
  could change them
- A write in one store can make a write in another try again. kb does that by itself

Whatever you choose, know that:

- kb commits straight to the default branch. In a repository that also holds code,
  developers must pull before they push
- Every save can start your CI. Exclude the store with a path filter, such as
  `paths-ignore: ["docs/**"]` in a GitHub Actions workflow, with the store's own
  directory
- Branch protection that stops direct pushes to the default branch blocks kb
- In a public repository anyone can read the author's name and email on every save
  and every lock, since both are commits. A lock also names the document being
  edited and the host it is edited on. A store locks documents unless its policy
  says otherwise. To take no locks, run `kb store config checkout <store>`, set
  `policy: default: "optimistic"` in the file, change any path policy that is
  `"exclusive"` to `"optimistic"`, and check it in
- The `config.cue` in the store's directory says what the store is: its name, the
  kind of text it holds, its metadata fields, and its policies. Without that file
  every command on the store's documents is refused. If it is lost, restore it with
  git: `kb doctor` names the last commit that held it

## A first session

Create a store in an existing GitHub repository, which may be empty or already hold
other stores, and check the setup. The last argument is a new directory at the root
of the repository, with any name you like:

```bash
kb store init acme github.com/acme/kb docs
kb doctor
```

The store's name, here `acme`, starts the address of every document in it, is the
same on every machine, and never changes. On another machine, run
`kb store register github.com/acme/kb`, which adds every store of the repository. Run
it again when the repository has a new one: `kb sync` names each store that is not on
your machine. To try kb without GitHub, run `kb store init acme --local`.

Start a document. kb prints the path of a file to edit, and an id that names the
document until it is saved:

```console
$ kb create acme:designs/login
/home/ada/.agents/p3bot/docstore/checkouts/acme-x4p2k9m7qa/k7m2p9x4qa/b3d5/k7m2p9x4qa-login.md
```

Write the document, set its status, and save both in one commit:

```bash
kb meta set k7m2p9x4qa status draft
kb checkin /home/ada/.agents/p3bot/docstore/checkouts/acme-x4p2k9m7qa/k7m2p9x4qa/b3d5/k7m2p9x4qa-login.md
```

From then on it has an address:

```bash
kb list acme:designs
kb search login
kb get acme:designs/login
kb checkout acme:designs/login
```

End every checkout with `kb checkin <path>` or `kb discard <path>`. A checkout's
lock never expires. When one is left behind, `kb lock list` shows who holds it, and
`kb lock release <document> --force` ends it.

## Settings for one store

Once a store is on this machine, you can save settings for it here. Every tool that
uses the store obeys them:

```bash
kb config set stores.acme.readonly true
kb config set stores.acme.author.email ada@acme.example
```

They stay with the store when you change its alias. `kb store forget` removes them
with the store.

## Help

`kb --help` lists every command, and `kb <command> --help` explains one.

## Output

Results go to stdout, as plain text or tab-separated values with no header. Notices
and errors go to stderr. kb never prompts. Its exit codes are listed in `kb --help`.

## Build from source

```bash
go build ./cmd/kb
go test ./...
```

## License

[MPL-2.0](LICENSE)
