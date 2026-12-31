---
title: 'feral contacts alias log'
parent: 'feral contacts alias'
---

# feral contacts alias log

Print this machine's alias stamps newest first, deletions included: the local time, the host that made the change, the alias, and either the address it points to or deleted.

## Usage

```
feral contacts alias log [-n <num>]
```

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
| `-n <num>` | Show at most this many entries. (default: 50) |

## Examples

- `feral contacts alias log` — List the 50 newest alias changes
- `feral contacts alias log -n 10` — List the 10 newest alias changes

---

[↑ feral](index.md) — [nav](nav.md)
