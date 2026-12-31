---
title: 'feral contacts alias'
has_children: true
parent: 'feral contacts'
---

# feral contacts alias

Give a contact a nickname, rename one by naming it, or remove one, in the contacts book (contacts.json) the TUI's alias browser edits. `contacts alias set <who> <alias>` takes an address, or an existing alias, which it then renames. A nickname another contact already answers to is refused unless --rename-old renames theirs to <alias>_old. `contacts alias export` and `import` move the stamps as one block, `sync` does that between the machines in config.json over ssh, and `log` lists the stamps newest first. Under --read-only setting, removing and importing are allowed, as in the TUI, because they record nothing about the server; under --dry-run they are refused and nothing is written.

## Usage

```
feral contacts alias <set|rm|export|import|sync|log> ...
```

## Subcommands

| Command | Description |
|---------|-------------|
| [set](contacts-alias-set.md) | Give a contact an alias. |
| [rm (del)](contacts-alias-rm.md) | Remove a contact alias. |
| [export](contacts-alias-export.md) | Print this machine's alias stamps. |
| [import](contacts-alias-import.md) | Apply alias stamps from stdin. |
| [sync](contacts-alias-sync.md) | Sync contact aliases with other machines. |
| [log](contacts-alias-log.md) | List alias changes newest first. |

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
- `feral contacts alias sync` — Sync aliases with your other machines

---

[↑ feral](index.md) — [nav](nav.md)
