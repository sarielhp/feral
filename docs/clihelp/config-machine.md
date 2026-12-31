---
title: 'feral config machine'
has_children: true
parent: 'feral config'
---

# feral config machine

Keep the list of your machines in config.json: each one's name, its ssh target, the path of feral there and a description. The list is this machine's own, never carried by config sync or config pull. This machine is marked with --this and named by this_machine.

## Usage

```
feral config machine <subcommand> [args...]
```

## Subcommands

| Command | Description |
|---------|-------------|
| [add](config-machine-add.md) | Register a machine in config.json. |
| [set](config-machine-set.md) | Change a registered machine's settings. |
| [rm (del)](config-machine-rm.md) | Remove a registered machine. |
| [list (ls)](config-machine-list.md) | List registered machines. |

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

- `feral config machine add tvalis --ssh tvalis --description office`
- `feral config machine add laptop --this`
- `feral config machine list`
- `feral config machine rm tvalis`

---

[↑ feral](index.md) — [nav](nav.md)
