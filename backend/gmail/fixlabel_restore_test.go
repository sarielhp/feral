package gmail

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sarielhp/feral/report"
	gmailapi "google.golang.org/api/gmail/v1"
)

// // names, creates the missing parent, then renames them back. When creating
// the parent fails, it returns the error without restoring the children,
// leaving them permanently renamed under a "<name>_tmp_<ts>" prefix.
func TestFixLabelHierarchyRestoresChildrenOnError(t *testing.T) {
	currentName := "Missing/Child"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/labels/Label_child"):
			body, _ := io.ReadAll(r.Body)
			var lbl gmailapi.Label
			if err := json.Unmarshal(body, &lbl); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			currentName = lbl.Name
			_ = json.NewEncoder(w).Encode(gmailapi.Label{Id: "Label_child", Name: lbl.Name})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/labels"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"code":500,"message":"backendError","errors":[{"domain":"global","reason":"backendError","message":"boom"}]}}`)
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer ts.Close()

	labels := []*gmailapi.Label{{Id: "Label_child", Name: "Missing/Child"}}
	err := fixLabelHierarchy(report.Discard(), newGmailTestService(t, ts), "Missing", labels)
	if err == nil {
		t.Fatal("err = nil; creating the parent label failed on the server and must be reported")
	}
	if currentName != "Missing/Child" {
		t.Errorf("label left named %q after the failed parent create; the temporary rename must be rolled back to %q", currentName, "Missing/Child")
	}
}
