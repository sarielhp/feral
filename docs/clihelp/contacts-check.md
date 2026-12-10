---
title: 'feral contacts check'
parent: 'feral contacts'
---

# feral contacts check

Check the contact book (contacts.json) for entries an import misread, and with --fix repair them there. Repaired: a name holding an address ("Jo <jo@x.example>" becomes "Jo"); two mutt aliases run together on one line, which left the first alias with the second's address (the first gets its own address back, and the second's alias goes to the contact holding its address); a list of addresses with no commas, read as one person who would get only the last address (it becomes a group under the same alias, and the misread contact is hidden); stray spaces or quotes around a name. Reported only, for you to fix in `contacts tui`: an address that does not parse, a contact with no address, and an alias that names two contacts. A repair to an imported contact is kept as your edit, beside what the source says, so the next import-mutt or sync does not bring the error back; fixing the source file as well is still worth doing. Each repair is made whole or not at all. Under --read-only or --dry-run, --fix shows what it would do and saves nothing.

## Usage

```
feral contacts check [--fix]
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
| `--fix` | Repair what can be repaired, in contacts.json. |

## Examples

- `feral contacts check` — Report malformed contacts
- `feral contacts check --fix` — Repair them
- `feral --dry-run contacts check --fix` — Show the repairs without saving

---

[↑ feral](index.md) — [nav](nav.md)
