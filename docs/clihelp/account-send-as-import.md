---
title: 'feral account send-as import'
parent: 'feral account send-as'
---

# feral account send-as import

Copy the addresses the server allows sending as into the selected account's send-as list: Fastmail identities (Settings -> Sending identities) and Gmail's accepted send-as aliases (Settings -> Accounts -> Send mail as). No mail is sent and nothing is removed: import only adds, and an address feral knows that the server no longer lists is reported, not deleted. A wildcard such as *@example.org is reported, not stored - add one address at a time with `send-as add`. Imported addresses are usable at once for --from and the compose picker and are not test-sent; run `account send-as add <address>` to verify one end to end. Under --dry-run it lists what would be added and saves nothing.

## Usage

```
feral account send-as import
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

## Examples

- `feral account send-as import`

---

[↑ feral](index.md) — [nav](nav.md)
