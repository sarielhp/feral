package jmap

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
)

// fuzzStubTransport answers every request with the canned status, content type
// and body a fuzz case chose.
type fuzzStubTransport struct {
	status      int
	contentType string
	body        []byte
}

func (s fuzzStubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: s.status,
		Status:     http.StatusText(s.status),
		Header:     http.Header{"Content-Type": []string{s.contentType}},
		Body:       io.NopCloser(bytes.NewReader(s.body)),
		Request:    req,
	}, nil
}

// FuzzJMAPProblemTransport holds problemTransport to its contract: it never
// panics, and every failed application/json response leaves a body that decodes
// as a RequestError carrying a status and a detail.
func FuzzJMAPProblemTransport(f *testing.F) {
	statuses := []int{200, 400, 429, 500, 503}
	contentTypes := []string{"application/json", "text/plain", ""}
	bodies := [][]byte{
		[]byte(`{}`),
		[]byte(`{"status":429,"detail":"slow"}`),
		[]byte(`{"error":"bad"}`),
		[]byte(`not json`),
		{},
		[]byte(`null`),
		[]byte(`[]`),
	}
	large := bytes.Repeat([]byte("a"), 5000)
	for _, status := range statuses {
		for _, ct := range contentTypes {
			for _, body := range bodies {
				f.Add(status, ct, body)
			}
			f.Add(status, ct, large)
		}
	}
	f.Fuzz(func(t *testing.T, statusCode int, contentType string, body []byte) {
		status := 100 + int(uint(statusCode)%500)
		req, err := http.NewRequest(http.MethodPost, "https://example.invalid/jmap", nil)
		if err != nil {
			t.Fatalf("building request: %v", err)
		}
		tr := problemTransport{next: fuzzStubTransport{status: status, contentType: contentType, body: body}}
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip returned an unexpected error: %v", err)
		}
		defer resp.Body.Close()
		if status < 400 || contentType != "application/json" {
			return
		}
		rewritten, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("reading rewritten body: %v", err)
		}
		var problem jmap.RequestError
		if err := json.Unmarshal(rewritten, &problem); err != nil {
			t.Fatalf("rewritten body is not a RequestError (%v): %q", err, rewritten)
		}
		if problem.Status == 0 {
			t.Fatalf("rewritten problem status is 0 for HTTP %d: %q", status, rewritten)
		}
		if problem.Detail == "" {
			t.Fatalf("rewritten problem detail is empty for HTTP %d: %q", status, rewritten)
		}
	})
}

// FuzzJMAPResponseOutcome exercises the outcome helpers over arbitrary JSON
// and arbitrary acknowledgement shapes: decoding must not panic, an answered
// query is required for queryResponseIDs, and missing acknowledgements must be
// reported in NotUpdated and NotDestroyed.
func FuzzJMAPResponseOutcome(f *testing.F) {
	f.Add([]byte(`{"type":"urn:ietf:params:jmap:error:limit","status":429,"detail":"slow"}`), "req-1", "req-2", true, true, true)
	f.Add([]byte(`{"type":"serverFail"}`), "", "", false, false, false)
	f.Add([]byte(`not json`), "a", "a", false, true, false)
	f.Add([]byte(`null`), "x", "y", true, false, true)
	f.Add([]byte(`[]`), "", "b", false, false, true)
	f.Add([]byte(`{}`), "id", "id", true, true, false)
	f.Fuzz(func(t *testing.T, rawJSON []byte, reqID1, reqID2 string, hasQuery, hasUpdated, hasDestroyed bool) {
		var reqErr jmap.RequestError
		_ = json.Unmarshal(rawJSON, &reqErr)
		var methodErr jmap.MethodError
		_ = json.Unmarshal(rawJSON, &methodErr)

		setResp := &email.SetResponse{}
		if hasUpdated {
			setResp.Updated = map[jmap.ID]*email.Email{jmap.ID(reqID1): nil}
		}
		if hasDestroyed {
			setResp.Destroyed = []jmap.ID{jmap.ID(reqID2)}
		}
		resp := &jmap.Response{
			Responses: []*jmap.Invocation{{Name: "Email/set", Args: setResp}},
		}
		if hasQuery {
			resp.Responses = append(resp.Responses, &jmap.Invocation{
				Name: "Email/query",
				Args: &email.QueryResponse{IDs: []jmap.ID{jmap.ID(reqID1)}},
			})
		}

		_ = setOutcomeError(resp)
		_ = methodOutcomeError(resp, "email/set", (*email.SetResponse)(nil))
		if err := methodOutcomeError(resp, "email/set", (*email.SetResponse)(nil)); err != nil {
			t.Fatalf("methodOutcomeError on an answered set: %v", err)
		}
		queryIDs, queryErr := queryResponseIDs(resp)
		if !hasQuery && queryErr == nil {
			t.Fatalf("queryResponseIDs returned %d ids and no error with no query response", len(queryIDs))
		}
		if err := checkedEmailSet(resp, []jmap.ID{jmap.ID(reqID1)}, []jmap.ID{jmap.ID(reqID2)}); err != nil {
			t.Fatalf("checkedEmailSet: %v", err)
		}
		if !hasUpdated && setResp.NotUpdated[jmap.ID(reqID1)] == nil {
			t.Fatalf("reqID1 %q absent from Updated but not marked in NotUpdated", reqID1)
		}
		if !hasDestroyed && setResp.NotDestroyed[jmap.ID(reqID2)] == nil {
			t.Fatalf("reqID2 %q absent from Destroyed but not marked in NotDestroyed", reqID2)
		}

		blobResp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(rawJSON))}
		_, _ = readBlobResponseBody(blobResp)
	})
}
