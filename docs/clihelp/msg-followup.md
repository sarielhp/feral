---
title: 'feral msg followup'
parent: 'feral msg'
---

# feral msg followup

msg followup --by <time> <id> records a reminder on a message you sent, due at that time (Q in the TUI, on a sent message, does the same). The record lives in followups.json in the download directory, beside snooze.json. A watcher -- feral watch, or the one the TUI runs while it is open -- checks each due reminder against the message's thread: a reply from anyone else closes it silently; no reply surfaces it once, in a saved "Awaiting reply" view, with one notification per account per poll. Without flags, msg followup lists what is being followed up.

## Usage

```
feral msg followup [flags] [<message-id>...]
```

## Parameters

| Parameter | Description |
|-----------|-------------|
| `[<message-id>...]` | Message IDs (short 8-character or full), of mail you sent. |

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
| `--by <time>` | Remind me by this time if no reply. |
| `-l, --list` | List follow-up reminders (the default). |
| `--forget` | Drop the reminders; move nothing. |

## Examples

- `feral msg followup --by +3d abc123de` — Chase a reply in three days
- `feral msg followup --by "monday 9am" abc123de` — Chase it Monday morning
- `feral msg followup --list` — List what is being followed up
- `feral msg followup --forget abc123de` — Stop chasing one message

## Times

Local time, as msg send --at reads it: "2026-11-20 08:00", "+2h", "+30m", "+1d", "today 17:00", "tomorrow 8am" or "monday 9am". A time already past is refused.

## Sent mail only

A reminder needs a message you sent: its From must be one of your own addresses. The sender of a received message cannot be chased for a reply to it.

## Read-only and dry runs

Recording a reminder is refused under --read-only and --dry-run, like msg snooze: the record would describe a chase nobody is keeping. Listing is always allowed, and forgetting under --dry-run is refused, since a dry run writes nothing.

---

[↑ feral](index.md) — [nav](nav.md)
