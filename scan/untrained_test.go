package scan

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/bogofiltertest"
)

// A filter that was never trained used to stop the scan on bogofilter's own
// message about a missing file; a trained one that fails still says why.
func TestClassifyWithUntrainedFilterSaysWhatToDo(t *testing.T) {
	bogofiltertest.Install(t, "#!/bin/sh\necho \"Can't open file 'wordlist.db'\" >&2\nexit 3\n")
	t.Setenv("BOGOFILTER_DIR", t.TempDir())
	if _, err := classifyWithBogofilter([]byte("Subject: x\n\nhi\n")); !errors.Is(err, errUntrained) {
		t.Errorf("err = %v, want errUntrained", err)
	}
}
