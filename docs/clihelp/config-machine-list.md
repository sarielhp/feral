---
title: 'feral config machine list'
parent: 'feral config machine'
---

# feral config machine list

Print one line per registered machine, sorted by name: the name, a * on this machine, its ssh target (or - when it has none), and its description.

## Usage

```
feral config machine list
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

- `feral config machine list`
- `feral config machine ls`

---

[↑ feral](index.md) — [nav](nav.md)
