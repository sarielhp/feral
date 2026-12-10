---
title: 'feral contacts lookup'
parent: 'feral contacts'
---

# feral contacts lookup

Show in full -- every address, alias, group, source and note -- the contacts that match <name>, a case-insensitive substring of a name, address, alias, group or note (several words must all match). Both the contact book and the addresses harvested from mail (`contacts harvest`) are searched; a harvested address a contact already has is not repeated. The best matches come first: an alias equal to <name>, then an alias it begins, then a name with a word it begins or an address it begins, then the rest; within each, the book before harvested addresses. At most ten are shown, with a note on stderr saying how many more matched; -n raises the limit, -a removes it. --json applies the same limit and prints no note.

## Usage

```
feral contacts lookup [flags] <name>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<name>` | Text to look for; quote several words. |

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
| `-n, --limit <num>` | Show at most this many contacts. (default: 10) |
| `-a, --all` | Show every matching contact. |

## Examples

- `feral contacts lookup dror` — The ten contacts best matching dror
- `feral contacts lookup -a dror` — Every contact matching dror
- `feral contacts lookup -n 25 "dave m"` — Up to 25 matching both words

---

[↑ feral](index.md) — [nav](nav.md)
