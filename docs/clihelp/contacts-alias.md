---
title: 'feral contacts alias'
has_children: true
parent: 'feral contacts'
---

# feral contacts alias

Give a contact a nickname, rename one by naming it, or remove one, in the contacts book (contacts.json) the TUI's alias browser edits. `contacts alias set <who> <alias>` takes an address, or an existing alias, which it then renames. A nickname another contact already answers to is refused unless --rename-old renames theirs to <alias>_old. Under --read-only this is allowed, as in the TUI, because it records nothing about the server; under --dry-run it is refused and nothing is written.

## Usage

```
feral contacts alias <set|rm> ...
```

## Subcommands

| Command | Description |
|---------|-------------|
| [set](contacts-alias-set.md) | Give a contact an alias. |
| [rm (del)](contacts-alias-rm.md) | Remove a contact alias. |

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

- `feral contacts alias set dror@example.com dror` — Give Dror the alias dror
- `feral contacts alias set dror d.cohen --rename-old` — Rename another holder's dror to dror_old
- `feral contacts alias rm dror` — Remove the alias dror

---

[↑ feral](index.md) — [nav](nav.md)
