---
title: 'feral config machine rm'
parent: 'feral config machine'
---

# feral config machine rm

Remove a machine from config.json. If it was this_machine, this_machine is cleared and the command says so; set it again with `feral config machine set NAME --this`.

## Usage

```
feral config machine rm <name>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<name>` | The registered machine to remove. |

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

- `feral config machine rm tvalis`
- `feral config machine del tvalis`

## Dry run

--dry-run says what it would remove and writes nothing.

## Read-only

--read-only is allowed: no mail server is touched.

---

[↑ feral](index.md) — [nav](nav.md)
