---
title: 'feral config machine set'
parent: 'feral config machine'
---

# feral config machine set

Change only the fields given: an explicitly empty --ssh "" or --feral "" clears it, while an omitted flag keeps its value. --this also sets this_machine. An unknown name is refused.

## Usage

```
feral config machine set <name> [--ssh T] [--feral P] [--description TEXT] [--this]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<name>` | The registered machine to change. |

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

- `feral config machine set tvalis --ssh sariel@tvalis.example`
- `feral config machine set tvalis --ssh ""` — Clear the ssh target
- `feral config machine set laptop --this`

## Dry run

--dry-run says what it would change and writes nothing.

## Read-only

--read-only is allowed: no mail server is touched.

---

[↑ feral](index.md) — [nav](nav.md)
