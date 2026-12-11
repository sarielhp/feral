---
title: 'feral contacts alias rm'
parent: 'feral contacts alias'
---

# feral contacts alias rm

Remove <alias> from the contact that answers to it. Only an alias the user gave can be removed; a nickname a contact's source carries stays until the source changes. Under --read-only this is allowed; under --dry-run it is refused and nothing is written.

## Usage

```
feral contacts alias rm <alias>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<alias>` | The nickname to remove. |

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

- `feral contacts alias rm dror` — Remove the alias dror

---

[↑ feral](index.md) — [nav](nav.md)
