---
title: 'feral contacts alias sync'
parent: 'feral contacts alias'
---

# feral contacts alias sync

Export alias stamps from the named machines over ssh (every registered machine with an ssh target when none is named), merge them with this machine's, apply the winners here, and import the saved table to each machine that answered. More than 5 deletions or repoints on any one side stops the sync unless --force is given. A machine that fails is reported and the others still sync. Under --read-only this is refused, as `config sync` is; under --dry-run it prints each side's changes and writes nothing.

## Usage

```
feral contacts alias sync [machine...] [--force]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[machine...]` | Registered machines with an ssh target. |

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
| `--force` | Apply more than 5 deletions or repoints. |

## Examples

- `feral contacts alias sync` — Sync with every other registered machine
- `feral --dry-run contacts alias sync tred` — See what a sync with tred would change
- `feral contacts alias sync --force` — Sync past the safety stop

---

[↑ feral](index.md) — [nav](nav.md)
