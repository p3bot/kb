# kb

A shared knowledge base for AI agents: designs, notes, standards, guides and prompts, kept as markdown in git.

Coding agents write useful documents, then leave them scattered across projects, machines and chat logs. kb gives those documents one home and every document an address, such as `acme:designs/login`. Any agent on any of your machines can find it, read it, and edit it without overwriting someone else's work.

It is a command-line tool for people who work with more than one agent, project or machine, and for teams whose agents need to share what they know.

```console
$ kb create acme:designs/login --file login.md --meta status=draft
acme:designs/login
committed: 53d4a15, with the staged metadata status

$ kb search signed tokens
acme:designs/login	Login flow

$ kb get acme:designs/login
# Login flow

Sessions use short-lived signed tokens.
```

## Why kb

- **Safe with many agents.** An agent checks a document out, edits the copy, and checks it in. Locks and checks against the latest version keep two agents, or two machines, from overwriting each other.
- **Your documents stay yours.** A store is a directory of markdown files in a git repository you control, on GitHub or on one machine only. Every save is a commit, so you have the full history.
- **Findable.** Search the text of every store at once, find a document or directory by part of its name, or list a directory in the order you choose.
- **Links that last.** Each document has an id that survives renames and moves. Documents can name each other, and kb shows the links in both directions.
- **Metadata you define.** Each store declares its own fields. A new one starts with status, summary, tags and related documents.
- **Built for agents.** Output is plain text with no prompts to get stuck on, and errors say what to do next. An included skill teaches your agents the workflow.

## Install

kb runs on Linux and macOS. It needs git 2.31 or later, and Go 1.27.1 or later to install it:

```bash
go install github.com/p3bot/kb/cmd/kb@latest
```

Then teach your agents to use it:

```bash
kb skill install
```

The skill is a copy, so run that command again after you update kb.

## Try it

A local store needs no GitHub account or token:

```bash
kb store init scratch --local
kb doctor
```

Agents edit documents in `~/.agents/p3bot`, outside the project they work in, so [allow your agents to use that directory](docs/setup.md#your-agents-permissions). Then ask one to "write this up as a design in kb".

To edit a document yourself, check it out, change the file at the path kb prints, and check it in:

```bash
kb checkout scratch:designs/login
kb checkin <path>
```

`kb --help` lists every command.

## Before you share a store on GitHub

Read [Setting up kb](docs/setup.md) before you create your first store there. It covers the [token](docs/setup.md#a-github-token) kb needs and [how to choose a repository](docs/setup.md#choosing-a-repository). In short:

- Anyone who can read the repository can read the store. In a public one, that includes the author's name and email on every save and lock.
- kb commits straight to the default branch, so branch protection that stops direct pushes blocks it.
- A store's name never changes, and deleted documents stay in the repository's history.

## More

- [Setting up kb](docs/setup.md): tokens, agent permissions, proxies, and sharing a store between machines
- [Report an issue](https://github.com/p3bot/kb/issues)

## Licence

[Mozilla Public License 2.0](LICENSE)
