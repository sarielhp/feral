---
title: 'feral account send-as'
has_children: true
parent: 'feral account'
---

# feral account send-as

An account may be allowed by its server to send as other From addresses. `send-as add` proves one works before feral records it: it sends a test message from the address to the account itself and checks that the message arrives with that From intact. `send-as import` copies the addresses the server lists, without sending mail. From then on, `msg send --from` and `msg reply --from` (which refuse any address that is neither the primary nor a send-as address) and the TUI's compose picker (F3) can send as it, and replies — and TUI forwards — to mail sent to it answer from it.

## Usage

```
feral account send-as <subcommand> [args...]
```

## Subcommands

| Command | Description |
|---------|-------------|
| [add](account-send-as-add.md) | Verify and add a send-as address. |
| [import](account-send-as-import.md) | Add the send-as addresses the server lists. |
| [list (ls)](account-send-as-list.md) | List an account's send-as addresses. |
| [rm (del)](account-send-as-rm.md) | Remove a send-as address. |
| [test](account-send-as-test.md) | Test-send each From address to an account. |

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
