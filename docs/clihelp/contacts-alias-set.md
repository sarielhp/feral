---
title: 'feral contacts alias set'
parent: 'feral contacts alias'
---

# feral contacts alias set

Give the contact at <who> the alias <alias>. <who> is an address, or an existing alias -- then that alias is renamed to <alias>. An address nobody is a contact for yet gains a manual contact, named by --name when given; for an existing contact --name renames it instead, in the same write as the alias. When <alias> already names another contact the set is refused and says so, unless --rename-old is given: then that holder's alias is renamed to <alias>_old (<alias>_old2, and so on, when that is taken too) and <alias> is saved here, both in one write. A nickname that comes from a contact's source -- a Google or mutt nickname, not one the user gave -- cannot be renamed away that way and is refused either way. Under --read-only this is allowed; under --dry-run it is refused and nothing is written.

## Usage

```
feral contacts alias set [flags] <who> <alias>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<who>` | An address, or an existing alias to rename. |
| `<alias>` | The nickname to give (or rename to). |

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
| `--rename-old` | Rename the other holder to <alias>_old. |
| `--name <name>` | Set the contact's name. |

## Examples

- `feral contacts alias set dror@example.com dror` — Give dror@example.com the alias dror
- `feral contacts alias set bob bobby` — Rename the alias bob to bobby
- `feral contacts alias set bob@example.com dror --rename-old` — Take dror, renaming its holder to dror_old
- `feral contacts alias set new@example.com newbie --name "New Person"` — Create a contact for a new address

---

[↑ feral](index.md) — [nav](nav.md)
