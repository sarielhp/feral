package backendtest

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/label"
)

// RefusesNestedNamesake runs act, which names a folder the account has only
// inside another one, and fails unless it is refused naming that folder, with
// nothing in sent: the requests that reached the server beyond its listings.
func RefusesNestedNamesake(t *testing.T, act func() error, sent *[]string) {
	t.Helper()
	err := act()
	var nested *label.NestedOnlyError
	if !errors.As(err, &nested) {
		t.Errorf("err = %v; want the nested folder named", err)
	}
	if len(*sent) != 0 {
		t.Errorf("the server was asked to change something: %v", *sent)
	}
}
