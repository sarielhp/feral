---
title: 'feral contacts rename'
parent: 'feral contacts'
---

# feral contacts rename

Give the contact <who> names -- an address, or an alias answering to it -- the display name <name>. The rename is yours, so it is kept beside what an imported contact's source says and survives the next sync or import; a group's name comes from its source and is refused, as an empty name is. Under --read-only this is allowed, as `contacts alias set` is, because it records nothing about the server; under --dry-run it reports what would change and writes nothing.

## Usage

```
feral contacts rename <who> <name>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<who>` | An address, or an existing alias. |
| `<name>` | The contact's new display name. |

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

- `feral contacts rename dror@example.com "Dror Cohen"` — Rename the contact at that address
- `feral contacts rename dror "Dror Cohen"` — Rename the contact answering to dror

---

[↑ feral](index.md) — [nav](nav.md)
