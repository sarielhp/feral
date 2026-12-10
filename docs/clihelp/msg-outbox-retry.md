---
title: 'feral msg outbox retry'
parent: 'feral msg outbox'
---

# feral msg outbox retry

A held message may already have been delivered: its send failed in a way that leaves the outcome unknown. Look for it in the account's Sent folder first; retry only one that is not there, and rm one that is.

## Usage

```
feral msg outbox retry <id>...
```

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

---

[↑ feral](index.md) — [nav](nav.md)
