---
title: 'feral config pull'
parent: 'feral config'
---

# feral config pull

Read another machine's feral configuration over ssh and add to this one whatever it lacks: settings, accounts with their rules, white and black lists, account aliases, links -- making their symlinks beside this feral -- contact aliases and the contacts made by hand (not groups), signatures, and the OAuth token of an account that has none here. Nothing is removed or replaced: a setting both machines have, set differently, keeps this machine's value and is listed. So a deletion does not travel, and something deleted here comes back from a machine that still has it. The settings of this machine -- download_dir, attachment_save_dir, editor, browser, save_locations -- are never taken, and neither is an mbox account, which is a file on the other machine. The other machine needs only ssh and tar, not feral; pull from each machine to the other to make both whole. --dry-run lists what would change and writes nothing.

## Usage

```
feral config pull [user@]host
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[user@]host` | The machine to pull from, as ssh names it. |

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

## Examples

- `feral --dry-run config pull tvalis` — See what would be added
- `feral config pull tvalis`

---

[↑ feral](index.md) — [nav](nav.md)
