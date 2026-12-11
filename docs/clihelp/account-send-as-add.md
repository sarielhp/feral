---
title: 'feral account send-as add'
parent: 'feral account send-as'
---

# feral account send-as add

Send a test message from the address to the account's own primary address and wait for it to arrive with that From intact; only then is the address recorded, and the check copies are moved to the trash. Where the server lists the addresses it allows sending as (Fastmail identities, Gmail send-as aliases), the address must be listed there first. --recheck runs the check again for an address already recorded and refreshes when it was verified. An address imported by `send-as import` can likewise be tested by `add` without needing --recheck.

## Usage

```
feral account send-as add <address> [--name <name>] [--wait <duration>] [--recheck]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<address>` | The bare email address to send as. |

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
| `--name <name>` | Display name the address sends under. |
| `--wait <duration>` | How long to wait for the check message. (default: 3m0s) |
| `--recheck` | Re-run the check for an added address. |

## Examples

- `feral account send-as add alias@example.org`
- `feral account send-as add alias@example.org --name Alias`
- `feral account send-as add alias@example.org --recheck`

## Modes

Refused under --read-only and --dry-run: the check sends mail and recording it writes the configuration.

---

[↑ feral](index.md) — [nav](nav.md)
