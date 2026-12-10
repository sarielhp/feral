// Package imap implements a read-only IMAP backend over go-imap v2.
//
// Version 1 can list folders, fetch and read messages and search the
// account. It never changes anything on the server, on three independent
// levels:
//
//   - folders are opened with EXAMINE (SelectOptions.ReadOnly) and bodies
//     are fetched with BODY.PEEK, so reading cannot set \Seen;
//   - every mutator on this client returns an error wrapping
//     errors.ErrUnsupported, so reaching the backend directly still does
//     nothing; and
//   - the mailops factory wraps every imap client in the read-only
//     decorator regardless of the account's read_only setting.
//
// A message ID names the folder, the folder's UIDVALIDITY and the UID
// (see id.go), because an IMAP UID alone means nothing: it is scoped to
// one mailbox under one UIDVALIDITY. Before a body is fetched by UID the
// folder is examined and its current UIDVALIDITY compared with the one
// in the ID; a folder recreated since the ID was minted has a new
// UIDVALIDITY and the same UID may now name a different message, so the
// fetch fails as not-found instead of returning that other message.
// Capabilities declares IDsChangeOnMove for the same reason: a UID does
// not survive a move to another mailbox.
package imap
