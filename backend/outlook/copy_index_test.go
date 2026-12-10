package outlook

import (
	"slices"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// TestCopyEmail_IndexesTheCopyUnderItsOwnID: Graph's /copy makes a new
// message and answers with its ID. The caching decorator, which knows only
// the original's, used to index that under the destination, so deleting or
// moving "the copy" from there acted on the original until the folder was
// listed again.
func TestCopyEmail_IndexesTheCopyUnderItsOwnID(t *testing.T) {
	c, _ := faultClient(t, &backendtest.FaultTransport{}, 5*time.Second)
	checking := mailclient.NewCheckingMailClient(c, "test", &cache.DiskCacheStore{Dir: c.config.AccountCache})
	if err := checking.CopyEmail([]email.ID{"m1"}, label.FromServer("Inbox"), label.FromServer("Archive")); err != nil {
		t.Fatalf("CopyEmail: %v", err)
	}
	archive, err := folderindex.IDs(c.config.AccountCache, "Archive")
	if err != nil || !slices.Equal(archive, []email.ID{"new-m1"}) {
		t.Errorf("Archive index = %v, %v; want the copy's own ID [new-m1]", archive, err)
	}
	if inbox, _ := folderindex.IDs(c.config.AccountCache, "Inbox"); !slices.Equal(inbox, []email.ID{"m1"}) {
		t.Errorf("Inbox index = %v, want the original [m1] left in place", inbox)
	}
}
