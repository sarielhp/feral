---
title: 'feral contacts alias import'
parent: 'feral contacts alias'
---

# feral contacts alias import

Read one alias stamp block from stdin and merge it into this machine's contacts book, applying each newer winner. More than 5 deletions or repoints are refused unless --force is given. Invalid entries are reported and dropped. Under --read-only this is allowed, as `contacts alias set` is, because aliases record no server state; under --dry-run it prints the preview and writes nothing.

## Usage

```
feral contacts alias import [--force]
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
| `--force` | Apply more than 5 deletions or repoints. |

## Examples

- `feral contacts alias import < stamps.txt` — Apply a stamp block read from a file
- `feral contacts alias import --force < stamps.txt` — Apply it even past the safety stop

---

[↑ feral](index.md) — [nav](nav.md)
