package interactive

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"testing"
	"time"
)

// place puts a message with the given text in one mailbox.
func (f *fakeJMAP) place(m fakeMessage, mailbox, raw string) {
	f.messages[m.id] = m
	f.raws[m.id] = raw
	f.in[m.id] = map[string]bool{mailbox: true}
}

// clone starts another server that holds what f holds and has seen nothing.
func (f *fakeJMAP) clone(t *testing.T) *fakeJMAP {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &fakeJMAP{t: t, user: f.user, mailbox: maps.Clone(f.mailbox), parents: maps.Clone(f.parents), raws: maps.Clone(f.raws),
		messages: maps.Clone(f.messages), in: map[string]map[string]bool{}}
	for id, in := range f.in {
		c.in[id] = maps.Clone(in)
	}
	c.serve(t)
	return c
}

// Changes is every request for a change the server has been sent.
func (f *fakeJMAP) Changes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.changes...)
}

func (f *fakeJMAP) upload(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changes = append(f.changes, "upload")
	id := fmt.Sprintf("up-%d", len(f.raws))
	f.raws[id] = string(body)
	writeJSON(w, map[string]any{"accountId": "acc1", "blobId": "blob-" + id, "type": "message/rfc822", "size": len(body)})
}

// create makes what a set or an import asks for: a mailbox, a message from an
// uploaded blob, or a submission or draft that is only acknowledged.
func (f *fakeJMAP) create(method string, objects, emails map[string]map[string]any) map[string]any {
	created := map[string]any{}
	for key, object := range objects {
		id := fmt.Sprintf("made-%d-%s", len(f.changes), key)
		if method == "Mailbox/set" {
			f.mailbox[id], _ = object["name"].(string)
			f.parents[id] = object["parentId"]
		}
		created[key] = map[string]any{"id": id, "blobId": "blob-" + id, "size": 1}
	}
	for key, object := range emails {
		id := fmt.Sprintf("imported-%d-%s", len(f.changes), key)
		blob, _ := object["blobId"].(string)
		f.messages[id] = fakeMessage{id: id, date: time.Now()}
		f.raws[id] = f.raws[blob[len("blob-"):]]
		f.in[id] = map[string]bool{}
		boxes, _ := object["mailboxIds"].(map[string]any)
		for mb := range boxes {
			f.in[id][mb] = true
		}
		created[key] = map[string]any{"id": id, "blobId": blob, "threadId": "t-" + id, "size": 1}
	}
	return map[string]any{"accountId": "acc1", "oldState": "e1", "newState": "e2", "created": created}
}

func (f *fakeJMAP) updateMailboxes(update map[string]map[string]any) map[string]any {
	updated := map[string]any{}
	for id, patch := range update {
		if _, ok := f.mailbox[id]; !ok {
			continue
		}
		if name, ok := patch["name"].(string); ok {
			f.mailbox[id] = name
		}
		if p, ok := patch["parentId"]; ok {
			f.parents[id] = p
		}
		updated[id] = nil
	}
	return updated
}

// threads answers that every message is a thread of its own.
func (f *fakeJMAP) threads(ids []string) map[string]any {
	list := []any{}
	for _, id := range ids {
		list = append(list, map[string]any{"id": id, "emailIds": []string{id[len("t-"):]}})
	}
	return map[string]any{"accountId": "acc1", "state": "t1", "list": list, "notFound": []string{}}
}
