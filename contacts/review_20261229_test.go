package contacts

import "testing"

func TestReviewDec29SourceBoundary(t *testing.T) {
	b := NewBook()
	b.Contacts = []Contact{{Source: "google:work2", Emails: []string{"b@example.org"}}}
	b.Hidden = []Contact{{Source: "google:work2", Emails: []string{"h@example.org"}, Notes: "keep"}}
	UpdateSource(b, "google:work", nil)
	if len(b.Contacts) != 1 || len(b.Hidden) != 1 {
		t.Fatalf("work2 visible=%d hidden=%d", len(b.Contacts), len(b.Hidden))
	}
}
