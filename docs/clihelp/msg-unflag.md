---
title: 'feral msg unflag'
parent: 'feral msg'
---

# feral msg unflag

Clear the flag from messages.

## Usage

```
feral msg unflag <message-id...>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<message-id...>` | One or more message IDs (short 8-character or full). |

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

- `feral msg unflag abc123de` — Unflag one message
- `feral msg unflag abc123de 9f8e7d6c` — Several at once

## Backends

Gmail (STARRED label), JMAP ($flagged keyword) and Outlook (flag status) carry a flag; an mbox account and an IMAP account refuse it as not supported.

## Read-only and dry runs

Refused under --read-only and --dry-run: the flag is recorded locally only when the server accepted it.

---

[↑ feral](index.md) — [nav](nav.md)
