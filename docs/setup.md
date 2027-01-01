# Setting up kb

Read [Choosing a repository](#choosing-a-repository) before you create a store on GitHub. Some of what it covers cannot be undone.

## A GitHub token

kb uses `GITHUB_TOKEN`, or the login of the GitHub CLI (`gh auth login`) when that is not set. It never stores a token. A store made with `--local` needs none.

A fine-grained token needs access to the store's repository, with the repository permission Contents set to read and write.

Read alone is enough for a store that you only read. Once you have added the store, set it read-only on this machine:

```bash
kb config set stores.acme.readonly true
```

## Your agent's permissions

Agents edit checked-out documents in `~/.agents/p3bot`, outside the project they work in. Allow each of your agents to read and edit that directory. In Claude Code, for example, add it to `~/.claude/settings.json`:

```json
{
  "permissions": {
    "additionalDirectories": ["~/.agents/p3bot"]
  }
}
```

kb cannot check this for you: `kb doctor` checks only that kb itself can write there.

## Your name on commits

Every save is a commit. Its author comes from your global git config, unless you set another for kb:

```bash
kb config set author.name "Ada Lovelace"
kb config set author.email ada@example.com
```

`kb config --help` lists every setting, and those you can save for one store.

## Proxies and certificates

`HTTPS_PROXY`, `NO_PROXY` and `SSL_CERT_FILE` are the only network settings that kb reads. Proxy and CA settings in your git config are ignored, and `kb doctor` points out those that would have mattered.

## Choosing a repository

A store is one directory at the root of a repository, and kb never touches the rest. A repository of its own is the simplest home for a store.

### What is permanent

- The store's name starts the address of every document in it. It is the same on every machine and never changes
- Every save is a commit in the repository's history, and deleting a document does not remove it from there

### Who can read and write

- Anyone who can read the repository can read the store
- In a public repository anyone can read the author's name and email on every save and every lock, since both are commits. A lock also names the document being edited and the host it is edited on
- A store locks documents unless its policy says otherwise. `kb store init --help` says how to take no locks. If the store's `config.cue` also has a policy of `"exclusive"` under `paths`, change that to `"optimistic"` too

### How it affects the repository

- kb commits straight to the default branch. In a repository that also holds code, developers must pull before they push
- Branch protection that stops direct pushes to the default branch blocks kb
- Every save can start your CI. Exclude the store with a path filter, such as `paths-ignore: ["docs/**"]` in a GitHub Actions workflow, with the store's own directory

### Several stores in one repository

A repository can hold several stores, such as one of documents and one of tickets, each in a directory of its own. They share its access rules, its history and its branch, so:

- Anyone who can push to one of the stores can push to them all. Scripts that agents run are safer in a repository of their own, since anyone who can push a document could change them
- A write in one store can make a write in another try again. kb does that by itself

## Creating and sharing a store

Create a store in an existing GitHub repository, which may be empty or already hold other stores, then check the setup. The last argument is a new directory at the root of the repository, with any name you like:

```bash
kb store init acme github.com/acme/kb docs
kb doctor
```

On another machine, add every store of the repository:

```bash
kb store register github.com/acme/kb
```

Run that again when the repository has a new store. `kb sync` names each one that is not on your machine.

Other p3bot tools keep tickets and scripts in stores the same way, and share one list of stores on each machine. kb can manage a store of any kind and link to what is in it, but reads and changes documents alone.

## If config.cue is lost

The `config.cue` in the store's directory says what the store is: its name, the kind of text it holds, its metadata fields and its policies. Without that file every command on the store's documents is refused. Restore it with git. Start from the fix that `kb doctor` prints, which leads to the last commit that held the file.
