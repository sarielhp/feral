---
title: 'feral rule rm'
parent: 'feral rule'
---

# feral rule rm

Remove an auto-labeling rule by sender email address, subject title, or list:<id> for a mailing-list rule.

## Usage

```
feral rule rm <email|title|list:<id>>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<email\|title\|list:<id>>` | Sender, title or list:<id> to remove. |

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

- `feral rule rm notifications@github.com`
- `feral rule rm list:dev.lists.example.org`

---

[↑ feral](index.md) — [nav](nav.md)
