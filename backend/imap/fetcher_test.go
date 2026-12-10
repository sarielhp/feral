package imap

import (
	"testing"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/sarielhp/feral/email"
)

// A FETCH response is kept as the requested body only when its UID is
// exactly the one asked for and it actually carries a body: another
// message's body, or a bodiless flags-only update, must never overwrite
// or stand in for the requested message.
func TestIsRequestedBody(t *testing.T) {
	body := []byte("Subject: requested\n\nrequested body")
	tests := []struct {
		name string
		uid  goimap.UID
		raw  []byte
		want bool
	}{
		{"matching UID with body", 7, body, true},
		{"wrong UID with body", 9, body, false},
		{"matching UID without body", 7, nil, false},
		{"matching UID with empty body", 7, []byte{}, false},
		{"wrong UID without body", 9, nil, false},
		{"zero UID with body", 0, body, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRequestedBody(7, tc.uid, tc.raw); got != tc.want {
				t.Errorf("isRequestedBody(7, %d, %d bytes) = %v, want %v", tc.uid, len(tc.raw), got, tc.want)
			}
		})
	}
}

// The keep decision applied across a whole response stream, as
// fetchOneBody applies it: a stray response arriving before or after the
// requested body must not displace it, and a bodiless update for the
// requested UID must not clear it.
func TestRequestedBodyAcrossResponses(t *testing.T) {
	requested := []byte("Subject: requested\n\nrequested body")
	stray := []byte("Subject: stray\n\nstray body")
	type response struct {
		uid goimap.UID
		raw []byte
	}
	tests := []struct {
		name      string
		responses []response
		want      []byte
	}{
		{"requested body only", []response{{7, requested}}, requested},
		{"stray body only is not kept", []response{{9, stray}}, nil},
		{"requested UID without body is not kept", []response{{7, nil}}, nil},
		{"stray before requested", []response{{9, stray}, {7, requested}}, requested},
		{"stray after requested does not overwrite", []response{{7, requested}, {9, stray}}, requested},
		{"bodiless update after requested does not clear it", []response{{7, requested}, {7, nil}}, requested},
		{"bodiless update before requested", []response{{7, nil}, {7, requested}}, requested},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var raw []byte
			for _, resp := range tc.responses {
				if isRequestedBody(7, resp.uid, resp.raw) {
					raw = resp.raw
				}
			}
			if tc.want == nil {
				if raw != nil {
					t.Errorf("kept body = %q, want nothing kept", raw)
				}
				return
			}
			if string(raw) != string(tc.want) {
				t.Errorf("kept body = %q, want %q", raw, tc.want)
			}
		})
	}
}

// A group fetch resolves each response to a requested ID before
// yielding it: a UID that was not requested, or a response with no
// body, is skipped, so no response is ever yielded under an empty ID.
func TestRequestedIDAcrossResponses(t *testing.T) {
	id7, err := mintID("INBOX", 42, 7)
	if err != nil {
		t.Fatal(err)
	}
	id8, err := mintID("INBOX", 42, 8)
	if err != nil {
		t.Fatal(err)
	}
	idsByUID := map[goimap.UID]email.ID{7: id7, 8: id8}
	body7 := []byte("Subject: seven\n\nseven")
	body8 := []byte("Subject: eight\n\neight")
	stray := []byte("Subject: stray\n\nstray")
	type response struct {
		uid goimap.UID
		raw []byte
	}
	type yielded struct {
		id  email.ID
		raw []byte
	}
	tests := []struct {
		name      string
		responses []response
		want      []yielded
	}{
		{"requested body", []response{{7, body7}}, []yielded{{id7, body7}}},
		{"UID not requested is skipped", []response{{9, stray}}, nil},
		{"requested UID without body is skipped", []response{{8, nil}}, nil},
		{"requested UID with empty body is skipped", []response{{8, []byte{}}}, nil},
		{"stray and bodiless skipped among requested", []response{{9, stray}, {7, body7}, {8, nil}, {8, body8}}, []yielded{{id7, body7}, {id8, body8}}},
		{"bodiless update before body", []response{{7, nil}, {7, body7}}, []yielded{{id7, body7}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []yielded
			for _, resp := range tc.responses {
				if id, ok := requestedID(idsByUID, resp.uid, resp.raw); ok {
					got = append(got, yielded{id, resp.raw})
				}
			}
			if len(got) != len(tc.want) {
				t.Fatalf("yielded %d bodies (%v), want %d (%v)", len(got), got, len(tc.want), tc.want)
			}
			for i, want := range tc.want {
				if got[i].id == "" {
					t.Errorf("yielded[%d] has an empty ID", i)
				}
				if got[i].id != want.id || string(got[i].raw) != string(want.raw) {
					t.Errorf("yielded[%d] = (%q, %q), want (%q, %q)", i, got[i].id, got[i].raw, want.id, want.raw)
				}
			}
		})
	}
}
