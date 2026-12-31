package show

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/pgp"
)

func TestReviewDec29AttachmentDisplay(t *testing.T) {
	raw := "Subject: mail\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nMessage\r\n--x\r\nContent-Type: text/plain; name=visible.txt\r\nContent-Disposition: attachment; filename=visible.txt\r\n\r\nhello\r\n--x--\r\n"
	m := processedMessage{id: "test", folder: "Inbox", entity: pgp.Result{Raw: []byte(raw)}}
	for _, asJSON := range []bool{false, true} {
		var out strings.Builder
		if err := m.render(Options{JSON: asJSON}, &out, &cfg_g.Config{}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "visible.txt") {
			t.Errorf("JSON=%t: %s", asJSON, out.String())
		}
	}
}
