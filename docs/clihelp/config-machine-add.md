---
title: 'feral config machine add'
parent: 'feral config machine'
---

# feral config machine add

Record a machine in config.json's machines map. Its name follows the account-name rule; --ssh is host or user@host (no default user is added, so ssh_config's User applies), --feral is an absolute or ~/ path, and --this also makes it this_machine. This command runs no ssh.

## Usage

```
feral config machine add <name> [--ssh T] [--feral P] [--description TEXT] [--this]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<name>` | The machine's name: letters, digits, - _. |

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
| `--ssh <target>` | SSH target: host or user@host; empty for none. |
| `--feral <path>` | Remote feral path: absolute or ~/; empty default. |
| `--description <text>` | What this machine is, for machine list. |
| `--this` | Make NAME the machine running here. |

## Examples

- `feral config machine add tvalis --ssh tvalis --description office`
- `feral config machine add tred --ssh sariel@tred.example --feral /opt/feral`
- `feral config machine add laptop --this`

## Dry run

--dry-run says what it would add and writes nothing.

## Read-only

--read-only is allowed: no mail server is touched.

---

[↑ feral](index.md) — [nav](nav.md)
