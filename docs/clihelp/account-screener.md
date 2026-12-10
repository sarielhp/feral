---
title: 'feral account screener'
parent: 'feral account'
---

# feral account screener

Turn the new-sender screener on or off for an account. When it is on, mail from a sender feral does not know -- not a contact, not on a list, no rule for it -- waits in the account's Screener folder for review instead of landing in the inbox. This setting records the choice; screening itself is not active yet. Mail with a List-Id is never screened.

## Usage

```
feral account screener <account_name> <on|off>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<account_name>` | The account to turn screening on or off for. |
| `<on\|off>` | on or off. |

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

- `feral account screener relay on`

---

[↑ feral](index.md) — [nav](nav.md)
