package outlook

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/sarielhp/feral/email"
)

// fuzzGraphTransport answers every request with the canned status and body a
// fuzz case chose.
type fuzzGraphTransport struct {
	status int
	body   []byte
}

func (s fuzzGraphTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: s.status,
		Status:     http.StatusText(s.status),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(s.body)),
		Request:    req,
	}, nil
}

// FuzzOutlookGraphPageDecode holds fetchGraphPageContext to its contract: it
// never panics, a status other than 200 is an error, and a 200 whose body is
// not valid JSON is an error.
func FuzzOutlookGraphPageDecode(f *testing.F) {
	statuses := []int{200, 401, 404, 429, 500, 503}
	bodies := [][]byte{
		[]byte(`{"value":[{"id":"f1","displayName":"Inbox"}],"@odata.nextLink":"https://graph.microsoft.com/next"}`),
		[]byte(`{"value":[]}`),
		[]byte(`{"error":{"code":"ErrorItemNotFound"}}`),
		[]byte(`{"value":[{"id":"truncated"`),
		[]byte(`not json`),
		{},
		[]byte(`null`),
		[]byte(`[]`),
		[]byte(`{}0`),
		[]byte(`{}garbage`),
	}
	for _, status := range statuses {
		for _, body := range bodies {
			f.Add(status, body)
		}
	}
	f.Fuzz(func(t *testing.T, statusCode int, body []byte) {
		status := 100 + int(uint(statusCode)%500)
		client := &http.Client{Transport: fuzzGraphTransport{status: status, body: body}}
		_, _, err := fetchGraphPageContext[map[string]any](
			context.Background(), client, "https://graph.microsoft.com/v1.0/me/mailFolders", "folders",
		)
		if status != http.StatusOK {
			if err == nil {
				t.Fatalf("fetchGraphPageContext accepted HTTP %d", status)
			}
			return
		}
		if !json.Valid(body) && err == nil {
			t.Fatalf("fetchGraphPageContext accepted invalid JSON: %q", body)
		}
	})
}

// FuzzOutlookTranslateExchangeIds holds IDTranslator.Translate and toImmutable
// to their contract: never panics, a failed status or invalid JSON gives an
// error and a nil map, and every returned ID pair is non-empty.
func FuzzOutlookTranslateExchangeIds(f *testing.F) {
	statuses := []int{200, 400, 429, 500}
	bodies := [][]byte{
		[]byte(`{"value":[{"sourceId":"a","targetId":"b"},{"sourceId":"","targetId":"c"}]}`),
		[]byte(`{"value":[]}`),
		[]byte(`{"value":[{"sourceId":"truncated"`),
		[]byte(`not json`),
		{},
		[]byte(`null`),
		[]byte(`{}0`),
		[]byte(`{}garbage`),
	}
	for _, status := range statuses {
		for _, body := range bodies {
			f.Add(status, body, "id1", "id2")
		}
	}
	f.Fuzz(func(t *testing.T, statusCode int, body []byte, id1, id2 string) {
		status := 100 + int(uint(statusCode)%500)
		client := &http.Client{Transport: fuzzGraphTransport{status: status, body: body}}
		tr := &IDTranslator{client: client}
		ids := []email.ID{email.ID(id1), email.ID(id2)}
		m, err := tr.Translate(context.Background(), ids)
		_, _ = tr.toImmutable(context.Background(), ids)
		if status != http.StatusOK || !json.Valid(body) {
			if err == nil || m != nil {
				t.Fatalf("Translate accepted HTTP %d with invalid JSON %q: map=%v err=%v", status, body, m, err)
			}
			return
		}
		if err != nil {
			return
		}
		for k, v := range m {
			if k == "" || v == "" {
				t.Fatalf("Translate returned an empty ID pair: %q -> %q", k, v)
			}
		}
	})
}
