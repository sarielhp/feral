---
title: 'feral rule add-list'
parent: 'feral rule'
---

# feral rule add-list

Add a local rule filing every message from a mailing list, named by its List-Id or by a cached message from it. List rules are applied by feral itself; they are not exported to the server.

## Usage

```
feral rule add-list <list-id|message_id> <lbl>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<list-id\|message_id>` | Mailing list ID or cached message ID. |
| `<lbl>` | The target label/folder hierarchy. |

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

- `feral rule add-list dev.lists.example.org %Lists/Dev`
- `feral rule add-list 12345 %Lists/Dev`

---

[↑ feral](index.md) — [nav](nav.md)
