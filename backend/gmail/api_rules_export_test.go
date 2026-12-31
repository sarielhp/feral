package gmail

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sarielhp/feral/cfg_g"

	gmailapi "google.golang.org/api/gmail/v1"
)

// ruleExportFake serves the Gmail labels and filters endpoints, recording
// every label and filter the exporter creates.
type ruleExportFake struct {
	mu             sync.Mutex
	labels         []*gmailapi.Label
	filters        []*gmailapi.Filter
	createdLabels  []*gmailapi.Label
	createdFilters []*gmailapi.Filter
	nextLabel      int
}

func (f *ruleExportFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/labels") && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]any{"labels": f.labels})
	case strings.HasSuffix(p, "/labels") && r.Method == http.MethodPost:
		var l gmailapi.Label
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &l)
		f.nextLabel++
		l.Id = fmt.Sprintf("Label_new%d", f.nextLabel)
		f.createdLabels = append(f.createdLabels, &l)
		_ = json.NewEncoder(w).Encode(&l)
	case strings.HasSuffix(p, "/settings/filters") && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]any{"filter": f.filters})
	case strings.HasSuffix(p, "/settings/filters") && r.Method == http.MethodPost:
		var filter gmailapi.Filter
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &filter)
		filter.Id = fmt.Sprintf("f%d", len(f.createdFilters)+1)
		f.createdFilters = append(f.createdFilters, &filter)
		_ = json.NewEncoder(w).Encode(&filter)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newRuleExportFake(t *testing.T) (*ruleExportFake, *httptest.Server) {
	t.Helper()
	fake := &ruleExportFake{}
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	return fake, ts
}

// A rule to Spam creates no server filter and no labels: Gmail filters cannot
// add SPAM, and the rule stays local for feral's scan to apply.
func TestExportSingleRuleSpamCreatesNothing(t *testing.T) {
	fake, ts := newRuleExportFake(t)
	srv := newGmailTestService(t, ts)
	rep := &bufferReporter{}
	config := &cfg_g.Config{}
	r := rule{Sender: "spam@example.com", Label: "[Gmail]/Spam"}

	created, skipped, err := exportSingleRule(rep, srv, config, &r, map[string]string{}, map[string]string{}, nil)
	if err != nil || created || !skipped {
		t.Fatalf("exportSingleRule = created=%v skipped=%v err=%v, want a local skip", created, skipped, err)
	}
	if r.Exported {
		t.Error("a Spam rule was marked exported")
	}
	if len(fake.createdLabels) != 0 || len(fake.createdFilters) != 0 {
		t.Errorf("Spam rule created %d label(s) and %d filter(s); want none",
			len(fake.createdLabels), len(fake.createdFilters))
	}
}

// A rule to Trash resolves the TRASH system ID and creates a filter adding it,
// without creating a "[Gmail]/Trash" user label.
func TestExportSingleRuleTrashUsesSystemLabel(t *testing.T) {
	fake, ts := newRuleExportFake(t)
	srv := newGmailTestService(t, ts)
	config := &cfg_g.Config{}
	r := rule{Sender: "junk@example.com", Label: "[Gmail]/Trash"}

	created, skipped, err := exportSingleRule(&bufferReporter{}, srv, config, &r, map[string]string{}, map[string]string{}, nil)
	if err != nil || !created || skipped {
		t.Fatalf("exportSingleRule = created=%v skipped=%v err=%v, want one filter", created, skipped, err)
	}
	if len(fake.createdLabels) != 0 {
		t.Errorf("Trash rule created %d label(s); want none", len(fake.createdLabels))
	}
	if len(fake.createdFilters) != 1 {
		t.Fatalf("created %d filters, want 1", len(fake.createdFilters))
	}
	action := fake.createdFilters[0].Action
	if action == nil || len(action.AddLabelIds) != 1 || action.AddLabelIds[0] != "TRASH" ||
		len(action.RemoveLabelIds) != 1 || action.RemoveLabelIds[0] != "INBOX" {
		t.Errorf("filter action = %+v, want add TRASH and remove INBOX", action)
	}
	if !r.Exported {
		t.Error("an exported Trash rule was not marked exported")
	}
}

// An existing filter adding TRASH is recognised for a Trash rule.
func TestExportSingleRuleTrashFindsExistingSystemFilter(t *testing.T) {
	fake, ts := newRuleExportFake(t)
	srv := newGmailTestService(t, ts)
	config := &cfg_g.Config{}
	r := rule{Sender: "junk@example.com", Label: "[Gmail]/Trash"}
	filters := []*gmailapi.Filter{{
		Id:       "f-old",
		Criteria: &gmailapi.FilterCriteria{From: "junk@example.com"},
		Action:   &gmailapi.FilterAction{AddLabelIds: []string{"TRASH"}, RemoveLabelIds: []string{"INBOX"}},
	}}

	created, skipped, err := exportSingleRule(&bufferReporter{}, srv, config, &r, map[string]string{}, map[string]string{}, filters)
	if err != nil || created || !skipped {
		t.Fatalf("exportSingleRule = created=%v skipped=%v err=%v, want an existing-filter skip", created, skipped, err)
	}
	if len(fake.createdFilters) != 0 || len(fake.createdLabels) != 0 {
		t.Errorf("existing filter still created %d filter(s), %d label(s)", len(fake.createdFilters), len(fake.createdLabels))
	}
	if !r.Exported {
		t.Error("a rule whose filter already exists was not marked exported")
	}
}

// An ordinary user label is still resolved and exported as before.
func TestExportSingleRuleOrdinaryLabelUnchanged(t *testing.T) {
	fake, ts := newRuleExportFake(t)
	srv := newGmailTestService(t, ts)
	config := &cfg_g.Config{}
	r := rule{Sender: "vendor@example.com", Label: "Projects/Vendor"}
	nameToID := map[string]string{"projects": "Label_8", "projects/vendor": "Label_9"}
	idToName := map[string]string{"Label_8": "Projects", "Label_9": "Projects/Vendor"}

	created, skipped, err := exportSingleRule(&bufferReporter{}, srv, config, &r, nameToID, idToName, nil)
	if err != nil || !created || skipped {
		t.Fatalf("exportSingleRule = created=%v skipped=%v err=%v, want one filter", created, skipped, err)
	}
	if len(fake.createdLabels) != 0 || len(fake.createdFilters) != 1 {
		t.Fatalf("ordinary label created %d label(s) and %d filter(s); want 0 and 1",
			len(fake.createdLabels), len(fake.createdFilters))
	}
	action := fake.createdFilters[0].Action
	if action == nil || len(action.AddLabelIds) != 1 || action.AddLabelIds[0] != "Label_9" ||
		len(action.RemoveLabelIds) != 1 || action.RemoveLabelIds[0] != "INBOX" {
		t.Errorf("filter action = %+v, want add Label_9 and remove INBOX", action)
	}
	if !r.Exported {
		t.Error("ordinary rule was not marked exported")
	}
}

// Every system-folder spelling resolves to its system label ID without
// creating a user label.
func TestEnsureLabelHierarchyResolvesSystemFolders(t *testing.T) {
	cases := map[string]string{
		"[Gmail]/Spam":            "SPAM",
		"Spam":                    "SPAM",
		"SPAM":                    "SPAM",
		"[Gmail]/Junk":            "SPAM",
		"[Gmail]/Trash":           "TRASH",
		"Trash":                   "TRASH",
		"TRASH":                   "TRASH",
		"[Gmail]/Bin":             "TRASH",
		"Bin":                     "TRASH",
		"INBOX":                   "INBOX",
		"Inbox":                   "INBOX",
		"DRAFTS":                  "DRAFT",
		"[Gmail]/Drafts":          "DRAFT",
		"[Google Mail]/Sent Mail": "SENT",
		"[Gmail]/Starred":         "STARRED",
	}
	for spelling, wantID := range cases {
		t.Run(spelling, func(t *testing.T) {
			fake, ts := newRuleExportFake(t)
			srv := newGmailTestService(t, ts)
			nameToID := map[string]string{}
			idToName := map[string]string{}
			got, err := ensureLabelHierarchyREST(&bufferReporter{}, srv, spelling, nameToID, idToName)
			if err != nil {
				t.Fatalf("ensureLabelHierarchyREST(%q): %v", spelling, err)
			}
			if got != wantID {
				t.Errorf("label ID = %q, want %q", got, wantID)
			}
			if len(fake.createdLabels) != 0 {
				t.Errorf("created %d label(s), want none", len(fake.createdLabels))
			}
		})
	}
}

// A user may have a label named Junk, and mail filed there is not spam.
func TestPlainJunkIsAUserLabel(t *testing.T) {
	_, ts := newRuleExportFake(t)
	srv := newGmailTestService(t, ts)
	nameToID := map[string]string{"junk": "Label_7"}
	got, err := ensureLabelHierarchyREST(&bufferReporter{}, srv, "Junk", nameToID, map[string]string{"Label_7": "Junk"})
	if err != nil || got != "Label_7" {
		t.Errorf("Junk resolved to %q, err %v; want the user's label", got, err)
	}
}

// Gmail would create a label inside [Gmail], which then passes for a system
// folder; feral refuses instead.
func TestNoLabelIsCreatedInsideGmailNamespace(t *testing.T) {
	for _, name := range []string{"[Gmail]", "[Gmail]/All Mail", "[Google Mail]/Clients"} {
		fake, ts := newRuleExportFake(t)
		srv := newGmailTestService(t, ts)
		if _, err := ensureLabelHierarchyREST(&bufferReporter{}, srv, name, map[string]string{}, map[string]string{}); err == nil {
			t.Errorf("%q was accepted", name)
		}
		if n := len(fake.createdLabels); n != 0 {
			t.Errorf("%q created %d label(s)", name, n)
		}
	}
}

// Learned spam is never "moved" to Spam itself, however Spam is spelled.
func TestSpamLearnRefusesEverySpamSpelling(t *testing.T) {
	for _, name := range []string{"SPAM", "[Gmail]/Spam", "[Google Mail]/Spam", "[Gmail]/Junk"} {
		if validateSpamDestinationLabel("SPAM", name) == nil {
			t.Errorf("%q was accepted as a destination for spam", name)
		}
	}
	if err := validateSpamDestinationLabel("SPAM", "LearnSpam"); err != nil {
		t.Errorf("LearnSpam refused: %v", err)
	}
}
