---
title: 'feral tui'
has_children: true
---

# feral tui

Open the interactive terminal email browser. With no arguments it opens on the default folder. A %folder argument opens on a folder: its label_prefix is matched case-insensitively as a substring of the full label path; one match opens it, several are printed and the program exits. A folder always needs its %: a bare word is never a folder. One existing .eml file opens that message read-only, as mbox view does. Any other arguments open compose, and each must be recognised: an existing file is attached, and a recipient is an exact alias, a contact's full name or one whole word of it (an error if it fits more than one contact), or an email address -- never a partial match. The write flags (-s, -c, -b, -a, -i, --body) apply to that compose, and open it on their own too. tui write takes the same arguments as write, including --resume.

## Usage

```
feral tui [flags] [arg...]
  feral tui %folder
  feral tui <file.eml>
  feral tui write [flags] [recipient...]
```

## Subcommands

| Command | Description |
|---------|-------------|
| [write](tui-write.md) | Write a message in your editor, then review. |

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[arg...]` | Recipient, file to attach, %folder, or a .eml file to view. |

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
| `--no-watch` | Do not watch for new mail while open. |

## Examples

- `feral tui`
- `feral tui pankaj` — Compose to pankaj
- `feral tui notes.txt pankaj -s "Notes"` — Compose to pankaj with notes.txt attached
- `feral tui %receipts`
- `feral tui saved.eml` — View one saved message, read-only
- `feral tui write boss@example.com -s Update` — Compose through a wrapper that opens the TUI

## New-mail notifications

While the TUI is open it runs the same watcher as feral watch, over every account's inbox once a minute, and shows a desktop notification when new mail arrives there; it stops when the TUI closes. A check is one small request per account. Its messages go to the diagnostics panel (Ctrl+D). Unlike feral watch it never sends the offline outbox. Only one watcher runs per download directory, so a second TUI, or a TUI beside feral watch, leaves the watching to the one already running. Turn it off with --no-watch, or for good with "tui_watch": false in config.json.

## Key hints

The message list ends with a one-line hint naming the keys for archive, snooze, triage, tag, filter, folders and help — a remapped key shows its own — with the cursor position at the right; at a narrow width whole hints drop rather than being cut. It is on by default: set "tui_key_hints": false in config.json to turn it off. The setting is this machine's own (config sync and config pull do not carry it), and the ; menu and the ;a move prompt take the same bottom line while they are open.

---

[↑ feral](index.md) — [nav](nav.md)
