package jmap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/email"
)

// problemTransport gives every failed response a body go-jmap can report.
// go-jmap decodes any application/json error body as RFC 7807 problem
// details; a JSON body that is not one -- a proxy's or load balancer's --
// decoded to a RequestError with status 0 and an empty message, so the
// failure read as "" and a 429 or 503 was never retried. Such a body is
// rewritten as a problem document carrying the real status and the body.
type problemTransport struct{ next http.RoundTripper }

func (t problemTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	resp, err := next.RoundTrip(req)
	if err != nil || resp.StatusCode < 400 || resp.Header.Get("Content-Type") != "application/json" {
		return resp, err
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	var problem jmap.RequestError
	if json.Unmarshal(body, &problem) != nil {
		problem = jmap.RequestError{}
	}
	// A problem document's status is optional; the HTTP status is not. Keep
	// what the server said and fill in only what it left out.
	if problem.Status == 0 {
		problem.Status = resp.StatusCode
	}
	if problem.Detail == "" {
		problem.Detail = strings.TrimSpace(fmt.Sprintf("HTTP %d %s %s", resp.StatusCode, http.StatusText(resp.StatusCode), body))
		if readErr != nil {
			problem.Detail += " (" + readErr.Error() + ")"
		}
	}
	body, _ = json.Marshal(problem)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// setOutcomeError is the failure an Email/set answer carries as a whole: a
// method-level error (serverFail, overQuota, ...) or no Email/set answer at
// all. Neither has a notUpdated or notDestroyed map, so a caller reading only
// those maps used to see nothing refused and report a change the server never
// made as done.
func setOutcomeError(resp *jmap.Response) error {
	answered := false
	for _, inv := range resp.Responses {
		switch r := inv.Args.(type) {
		case *jmap.MethodError:
			return fmt.Errorf("JMAP Email/set failed: %s", r.Error())
		case *email.SetResponse:
			answered = true
		}
	}
	if !answered {
		return fmt.Errorf("JMAP server sent no Email/set response")
	}
	return nil
}

// methodOutcomeError is the failure a single-method answer carries as a
// whole: a method-level error (serverFail, overQuota, ...) or no answer of
// the expected type at all. expected is a nil pointer to the response type
// the call asked for, e.g. (*mailbox.GetResponse)(nil). A caller reading
// only the response it hoped for otherwise sees an empty result and reports
// it as done -- an empty mailbox list, "no identity found", a rename that
// never happened.
func methodOutcomeError(resp *jmap.Response, method string, expected any) error {
	expectedType := reflect.TypeOf(expected)
	answered := false
	if resp != nil {
		for _, inv := range resp.Responses {
			if r, ok := inv.Args.(*jmap.MethodError); ok {
				return fmt.Errorf("%s: %s", method, r.Error())
			}
			if reflect.TypeOf(inv.Args) == expectedType {
				answered = true
			}
		}
	}
	if !answered {
		return fmt.Errorf("%s: the server sent no response", method)
	}
	return nil
}

// queryResponseIDs is the result of an Email/query call: its IDs, or the
// failure the answer carries as a whole. No Email/query response at all is
// not an empty folder -- that reading clears a folder index, reports Spam
// already empty and search with no matches, although the server may hold
// plenty.
func queryResponseIDs(resp *jmap.Response) ([]jmap.ID, error) {
	if err := methodOutcomeError(resp, "email/query", (*email.QueryResponse)(nil)); err != nil {
		return nil, err
	}
	for _, inv := range resp.Responses {
		if r, ok := inv.Args.(*email.QueryResponse); ok {
			return r.IDs, nil
		}
	}
	// Unreachable: methodOutcomeError found a QueryResponse above.
	return nil, fmt.Errorf("email/query: the server sent no response")
}

// A missing acknowledgement is a failure too. Updated values may be null
// under JMAP, so use key presence and normalize omissions for all callers.
func checkedEmailSet(resp *jmap.Response, updated, destroyed []jmap.ID) error {
	if err := setOutcomeError(resp); err != nil {
		return err
	}
	for _, inv := range resp.Responses {
		r, ok := inv.Args.(*email.SetResponse)
		if !ok {
			continue
		}
		r.NotUpdated = unconfirmedIDs(updated, r.Updated, r.NotUpdated)
		gone := make(map[jmap.ID]*email.Email, len(r.Destroyed))
		for _, id := range r.Destroyed {
			gone[id] = nil
		}
		r.NotDestroyed = unconfirmedIDs(destroyed, gone, r.NotDestroyed)
	}
	return nil
}

func unconfirmedIDs(ids []jmap.ID, accepted map[jmap.ID]*email.Email, refused map[jmap.ID]*jmap.SetError) map[jmap.ID]*jmap.SetError {
	missing := "server did not confirm the requested change"
	for _, id := range ids {
		_, confirmed := accepted[id]
		_, rejected := refused[id]
		if (confirmed && !rejected) || refused[id] != nil {
			continue
		}
		if refused == nil {
			refused = make(map[jmap.ID]*jmap.SetError)
		}
		refused[id] = &jmap.SetError{Type: "unconfirmed", Description: &missing}
	}
	return refused
}
