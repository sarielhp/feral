---
title: 'feral tui write'
parent: 'feral tui'
---

# feral tui write

Each recipient, here and in -c and -b, must be an exact alias, a contact's full name, one whole word of a name, or a whole address; an address gains its contact's name only when it is exactly theirs. Anything else, and anything ambiguous, is an error before the compose screen opens: command-line recipients are never fuzzy-matched. Inside the compose screen, Tab completion and the F5 picker do search fuzzily.

## Usage

```
feral tui write [flags] [recipient...]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[recipient...]` | Exact alias, full name, one whole name word, or address. |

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
| `-s, --subject <text>` | Email subject line. |
| `-c, --cc <address>` | Carbon copy (Cc) recipient address (comma-separated). |
| `-b, --bcc <address>` | Bcc recipient (comma-separated). |
| `-a, --attach <path>` | Attach files; repeat, comma-separate, or quote a glob. |
| `-i, --include <path>` | Path to file containing initial email body. |
| `--body <text>` | Inline initial email body text. |
| `-r, --resume <id>` | Reopen a saved draft by ID (see 'drafts ls'). |

## Examples

- `feral tui write` — Open interactive editor to compose a new message
- `feral tui write boss@company.com -s "Status Report"` — Compose email with pre-filled recipient and subject
- `feral tui write -s "Patch review" -a fix.patch dev-list` — Compose with attachment and contact alias
- `feral tui write -i notes.txt colleague@example.com` — Compose starting with body from file in editor
- `feral tui write -a "*.pdf" -a notes.txt boss@company.com` — Attach every PDF here, quoted so feral expands it, and one more file
- `feral tui write boss < notes.txt` — Start the body from a file redirected to stdin; boss is a contact alias
- `feral tui write --resume 2026/09/30/125` — Reopen a saved draft on the review screen

---

[↑ feral](index.md) — [nav](nav.md)
