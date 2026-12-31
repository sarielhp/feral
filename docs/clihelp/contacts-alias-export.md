---
title: 'feral contacts alias export'
parent: 'feral contacts alias'
---

# feral contacts alias export

Print this machine's alias stamp table as one block on stdout. This is what `contacts alias sync` runs on the other machine over ssh. It writes nothing, so it is allowed under --read-only and --dry-run.

## Usage

```
feral contacts alias export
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

## Examples

- `feral contacts alias export` — Print the alias stamps as one block

---

[↑ feral](index.md) — [nav](nav.md)
