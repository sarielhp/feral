---
title: 'feral account send-as test'
parent: 'feral account send-as'
---

# feral account send-as test

Send one test message per From address of the selected account — its primary address and every send-as address, or only the addresses named — To the --to account's send address, each with its own subject `feral send-as test <token>`. It then reads the --to account until every message arrives or the wait ends, and reports each address as arrived (From intact), arrived rewritten (the server changed From to the address shown), not arrived (it may be in the receiving account's spam folder), or not sent. A send-as address that arrived intact gets its verified date recorded, and afterwards the copies are moved to the trash in both accounts unless --keep is given. One shared --wait bounds all the messages: it is the total time allowed for every address, not a time per address. Refused under --read-only, because it sends mail; under --dry-run it lists what it would send and sends nothing.

## Usage

```
feral account send-as test --to <account> [address...] [--wait <duration>] [--keep]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[address...]` | Only test these From addresses. |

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
| `--to <account>` | The account the test messages are sent to. |
| `--wait <duration>` | How long to wait for all the test messages. (default: 3m0s) |
| `--keep` | Keep the test messages instead of trashing them. |

## Examples

- `feral account send-as test --to testbox`
- `feral account send-as test --to testbox alias@example.com`

## Modes

Refused under --read-only: it sends mail. Under --dry-run it lists what it would send and sends nothing.

---

[↑ feral](index.md) — [nav](nav.md)
