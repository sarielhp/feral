package scan

import (
	"bytes"
	"mime"
	"net/mail"
	"testing"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/unicodetest"
)

// The allowed-languages check judges what a message says, never who sent it:
// with only English allowed, an English message from anyone in the invented
// set -- Greek, Cyrillic, Hebrew, Arabic, Devanagari, Thai, CJK -- is not
// marked, whether the name arrives encoded or raw.
func TestScan_SenderNameIsNotALanguage(t *testing.T) {
	hamBogofilter(t)
	config := &cfg_g.Config{}
	config.AllowedLanguages = []string{"english"}
	for _, p := range unicodetest.People {
		for _, name := range []string{mime.BEncoding.Encode("UTF-8", p.Name), p.Name} {
			raw := []byte("From: " + name + " <" + p.Email + ">\r\n" +
				"Subject: hello\r\nDate: Mon, 2 Jan 2026 15:04:05 -0700\r\n\r\nplain text\r\n")
			m, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			_, checks, _, err := scanUncachedMessage(raw, m, "hello", config)
			if err != nil {
				t.Fatal(err)
			}
			if checks&msg.CheckLanguage != 0 {
				t.Errorf("%s (%s): the language check fired on the sender's name", name, p.Stress)
			}
		}
	}
}
