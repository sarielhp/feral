package email

import (
	"encoding/base64"
	"net/mail"
	"strings"
	"testing"
)

func TestDrawOutlookReactions(t *testing.T) {
	tests := []struct{ in, want string }{
		{"[celebrate]     Dana Okafor reacted to your message:\r\n____\r\nFrom: me", "🎉     Dana Okafor reacted to your message:\r\n____\r\nFrom: me"},
		{"[Like] Dana reacted to your message:", "👍 Dana reacted to your message:"},
		{"  [heart]  Dana reacted to your message:", "  ❤  Dana reacted to your message:"},
		{"[clap] Dana reacted to your message:", "[clap] Dana reacted to your message:"}, // unknown: as sent
		{"[like] this idea a lot", "[like] this idea a lot"},                             // not a notice
		{"I said [laugh] and she reacted to it", "I said [laugh] and she reacted to it"}, // not at a line start
	}
	for _, tt := range tests {
		if got := DrawOutlookReactions(tt.in); got != tt.want {
			t.Errorf("DrawOutlookReactions(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// The shape Outlook sends: multipart/alternative, a base64 plain part naming
// the reaction in brackets and an HTML part showing it as a remote image.
func TestExtractPlainBodyText_OutlookReaction(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	raw := "From: \"Okafor, Dana\" <dana@uni.example>\r\nSubject: RE: proof\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"b\"\r\n\r\n" +
		"--b\r\nContent-Type: text/plain; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		b64("[celebrate]     Okafor, Dana reacted to your message:\r\n________________________________\r\nFrom: Me <me@home.example>\r\n") + "\r\n" +
		"--b\r\nContent-Type: text/html; charset=\"utf-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		b64(`<table><tr><td><img alt="celebrate" src="https://outlook-1.cdn.office.net/assets/reaction/celebrate.png"></td>`+
			`<td>Okafor, Dana reacted to your message:</td></tr></table>`) + "\r\n--b--\r\n"
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	body, err := ExtractPlainBodyText(msg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body, "🎉     Okafor, Dana reacted to your message:") {
		t.Errorf("body starts %q", strings.SplitN(body, "\n", 2)[0])
	}
}
