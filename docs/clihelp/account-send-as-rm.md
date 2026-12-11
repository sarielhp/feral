---
title: 'feral account send-as rm'
parent: 'feral account send-as'
---

# feral account send-as rm

Forget a send-as address of the selected account: feral will refuse it for --from and the compose picker again. Nothing changes on the server, where the address may still be allowed; add it back with `account send-as add` to re-verify it, or with `account send-as import` if the server still lists it.

## Usage

```
feral account send-as rm <address>
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `<address>` | The send-as address to remove. |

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

- `feral account send-as rm alias@example.org`

## Modes

Allowed under --read-only, like `account display-name`; refused under --dry-run, which writes no configuration.

---

[↑ feral](index.md) — [nav](nav.md)
