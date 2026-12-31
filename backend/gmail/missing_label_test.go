package gmail

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

// A label that does not exist used to be listed as an empty folder, where the
// other backends say that there is none.
func TestListingAMissingLabelIsAnError(t *testing.T) {
	ts := httptest.NewServer(fakeGmail())
	defer ts.Close()
	srv := newGmailTestService(t, ts)
	config := &cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}
	if _, err := listFolder(t.Context(), report.Discard(), srv, config, "Nowhere"); !errors.Is(err, errLabelNotFound) {
		t.Errorf("err = %v, want errLabelNotFound", err)
	}
	if ids, err := listFolder(t.Context(), report.Discard(), srv, config, "Archive"); err != nil || len(ids) != 2 {
		t.Errorf("Archive lists %v, %v; want its two messages", ids, err)
	}
}
