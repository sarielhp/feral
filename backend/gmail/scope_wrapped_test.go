package gmail

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
	"google.golang.org/api/googleapi"
)

// // so a googleapi.Error wrapped with %w -- which is how gmailFilters and
// exportRulesToGmailREST pass the failures they already contextualised --
// is no longer recognised. HandleScopeError then neither deletes the
// stale-scope token nor returns the insufficient-scopes error.
func TestIsInsufficientScopeErrorWrapped(t *testing.T) {
	scopeErr := &googleapi.Error{
		Code:    http.StatusForbidden,
		Message: "Insufficient Permission",
		Errors:  []googleapi.ErrorItem{{Reason: "insufficientPermissions", Message: "Insufficient Permission"}},
	}
	wrapped := fmt.Errorf("failed to list Gmail labels: %w", scopeErr)
	if !IsInsufficientScopeError(wrapped) {
		t.Fatalf("IsInsufficientScopeError(wrapped scope error) = false, want true")
	}

	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token.json")
	if err := os.WriteFile(tokenPath, []byte(`{"access_token":"stale-scope"}`), 0600); err != nil {
		t.Fatalf("seed token: %v", err)
	}
	cfg := &Config{Paths: cfg_g.Paths{ConfigDir: dir}}
	err := HandleScopeError(report.Discard(), cfg, wrapped)
	if err == nil {
		t.Fatal("HandleScopeError returned nil for a scope failure")
	}
	if _, statErr := os.Stat(tokenPath); !os.IsNotExist(statErr) {
		t.Errorf("stale-scope token still present (stat err = %v); HandleScopeError must delete it", statErr)
	}
}
