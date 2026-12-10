---
title: 'feral config sync'
parent: 'feral config'
---

# feral config sync

Keep this machine's configuration in step with sync_dir, a directory that another program -- git, sync_all -- carries between machines. A change made on one side since the last sync is copied to the other, a deletion included; a setting both sides changed differently is a conflict, listed every sync and kept as each side has it until --take settles it or it is edited again on one side. Only the shared settings, signatures and the aliases given to contacts travel: never a password, a key or a token, nor this machine's paths, editor, browser, read_only or default_account, nor an mbox account. An account that arrives needs a sign-in here; one removed elsewhere leaves this machine's config, and its token and cache stay to be deleted by hand. feral never runs git: commit, push and pull the directory around a sync.

## Usage

```
feral config sync [--init <dir>] [--take local|remote [path...]]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[path...]` | With --take, the conflicts to settle, as listed. |

## Flags

| Flag | Description |
|------|-------------|
| `-A, --account <name>` | Target account name |
| `--account-index N` | Target account by config index (also -N) |
| `--read-only` | Block server writes (cache still updates) |
| `-D, --dry-run` | Report changes only; implies --read-only |
| `-v, --verbose` | Enable verbose output |
| `--json` | Emit result as JSON on stdout |
| `--logappend` | Append to existing logs instead of truncating |
| `--version` | Print the version number and exit |
| `--init <dir>` | Start syncing with dir: a first contact. |
| `--take <side>` | Settle conflicts with local or remote values. |

## Examples

- `feral config sync --init ~/sync/feral` — Start syncing with ~/sync/feral
- `feral --dry-run config sync` — See what a sync would change
- `feral config sync --take remote limit` — Take sync_dir's limit

## Starting

On the first machine, --init <dir> exports to the directory and records it as sync_dir; make it a git repository and push it. On another machine, clone it and --init the clone: the two configurations are merged with nothing deleted, and a setting still at what a first run writes takes the other machine's. --init again starts over with another directory.

## Conflicts

--take local keeps this machine's value, --take remote sync_dir's; with no path it settles every open conflict. A path that is not an open conflict is refused.

## Dry run

--dry-run lists both directions and the conflicts, and writes nothing. --read-only refuses the command.

---

[↑ feral](index.md) — [nav](nav.md)
