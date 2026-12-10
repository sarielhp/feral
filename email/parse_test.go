package email

import (
	"encoding/base64"
	"strings"
	"testing"
)

// TestSubjectMatching drives the one matcher every command now shares:
// `scan`, `splice` and `split`. The last of these used to compile its own
// always-anchored glob, so the cases marked below changed meaning when it
// was routed here -- that is the behaviour change, pinned.
func TestSubjectMatching(t *testing.T) {
	tests := []struct {
		subject string
		pattern string
		want    bool
	}{
		// Bracketed prefix patterns (Defect 4 regression)
		{"[JIRA] Task #101", "[JIRA]*", true},
		{"[jira] Task #101", "[JIRA]*", true},
		{"Java update", "[JIRA]*", false},
		{"Task [JIRA] #101", "[JIRA]*", false},
		{"Re: [PATCH] Fix bug", "*[PATCH]*", true},
		{"Unrelated email", "*[PATCH]*", false},
		{"[GitHub] PR #42", "[GitHub]*", true},
		{"Git hub update", "[GitHub]*", false},

		// Standard wildcard matching
		{"Urgent meeting today", "*urgent*", true},
		{"urgent!", "urgent?", true},
		{"urgent12", "urgent?", false},
		{"Quarterly Report", "*report", true},
		{"Report quarterly", "*report", false},

		// Plain substring fallback (no wildcards)
		{"Important announcement", "announcement", true},
		{"Unrelated subject", "announcement", false},

		// Escaped metacharacters
		{"file.txt attached", "file.*", true},
		{"filextxt attached", "file.*", false},
		{"price is $100", "*$100*", true},
		{"call (555) now", "*(555)*", true},

		// Absorbed from cli.matchPattern, which `split` used until the two
		// matchers were unified.
		{"Invoice #1234", "*invoice*", true},
		{"Billing department", "*invoice*", false},
		{"RE: urgent meeting request", "*urgent*", true},
		{"Exactly-this", "exactly-this", true},
		{"Subject with / slash", "*/*", true},
		// CHANGED by the unification: a pattern with no wildcard is a substring
		// test, not an equality test. Under `split`'s old anchored glob this was
		// false, so `split src invoice dst --do` silently moved nothing while
		// `splice --pattern invoice` on the same mailbox moved plenty.
		{"not exactly-this", "exactly-this", true},
	}

	for _, tt := range tests {
		matches, err := CompilePattern(tt.pattern)
		if err != nil {
			t.Errorf("CompilePattern(%q): %v", tt.pattern, err)
			continue
		}
		if got := matches(tt.subject); got != tt.want {
			t.Errorf("CompilePattern(%q) on %q = %v, want %v", tt.pattern, tt.subject, got, tt.want)
		}
	}
}

func TestCompilePattern(t *testing.T) {
	matcher, err := CompilePattern("invoice-????-*")
	if err != nil {
		t.Fatalf("CompilePattern failed: %v", err)
	}

	tests := []struct {
		subject string
		want    bool
	}{
		{"INVOICE-2026-FINAL", true},
		{"invoice-abcd-xyz", true},
		{"invoice-123-x", false},
		{"other subject", false},
	}

	for _, tt := range tests {
		if got := matcher(tt.subject); got != tt.want {
			t.Errorf("matcher(%q) = %v, want %v", tt.subject, got, tt.want)
		}
	}

	// Non-wildcard fast path
	plainMatcher, err := CompilePattern("payment")
	if err != nil {
		t.Fatalf("CompilePattern for plain substring failed: %v", err)
	}
	if !plainMatcher("Payment received for order 42") {
		t.Error("expected plainMatcher to match case-insensitively")
	}
	if plainMatcher("Receipt for order 42") {
		t.Error("expected plainMatcher not to match unrelated subject")
	}
}

func TestCompilePattern_LiteralCaseInsensitiveNoAlloc(t *testing.T) {
	matcher, err := CompilePattern("invoice")
	if err != nil {
		t.Fatalf("CompilePattern failed: %v", err)
	}

	tests := []struct {
		subject string
		want    bool
	}{
		{"URGENT INVOICE #123", true},
		{"Monthly Invoice Due", true},
		{"invOICE details", true},
		{"Receipt for purchase", false},
	}

	for _, tt := range tests {
		if got := matcher(tt.subject); got != tt.want {
			t.Errorf("matcher(%q) = %v, want %v", tt.subject, got, tt.want)
		}
	}

	// The race detector makes sync.Pool drop a quarter of what regexp puts
	// back, and each miss rebuilds a matcher: about one -race run in thirty
	// counted an allocation here that a normal build never makes.
	if raceEnabled {
		return
	}
	allocs := testing.AllocsPerRun(100, func() {
		_ = matcher("URGENT INVOICE FOR PAYMENT")
	})
	if allocs > 0 {
		t.Errorf("expected 0 allocations per match run, got %f", allocs)
	}
}

// TestParseReader_StripsEscapeSequencesFromSubjectAndSender is a
// security-review finding: Subject and From/FromRaw are shown verbatim in
// the TUI's message list, detail headers, and the CLI's `show` command,
// with no escape-sequence stripping anywhere between parsing and the
// terminal. A malicious email could embed ANSI/OSC escape sequences in its
// Subject or sender name to manipulate the terminal display (hide text,
// move the cursor, alter the window title, or worse on terminals that
// support dangerous OSC codes). ParseReader is the single place every
// display path gets Email.Subject/FromRaw/FromEmail from, so stripping
// there closes it for all of them at once.
func TestParseReader_StripsEscapeSequencesFromSubjectAndSender(t *testing.T) {
	raw := "From: Attacker \x1b]0;pwned\x07<attacker@example.com>\r\n" +
		"To: Victim \x1b[2J<victim@example.com>\r\n" +
		"Subject: Hello\x1b[2Jworld\r\n" +
		"Date: Mon, 02 Jan 2026 15:04:05 +0000\r\n" +
		"\r\n" +
		"body\r\n"

	got := ParseReader(strings.NewReader(raw), "id1", "")
	if got == nil {
		t.Fatal("ParseReader returned nil")
	}
	if strings.ContainsAny(got.Subject, "\x1b\x07") {
		t.Errorf("Subject still contains an escape byte: %q", got.Subject)
	}
	if strings.ContainsAny(got.FromRaw, "\x1b\x07") {
		t.Errorf("FromRaw still contains an escape byte: %q", got.FromRaw)
	}
	if strings.ContainsAny(got.FromEmail, "\x1b\x07") {
		t.Errorf("FromEmail still contains an escape byte: %q", got.FromEmail)
	}
	if strings.ContainsAny(got.ToRaw, "\x1b\x07") {
		t.Errorf("ToRaw still contains an escape byte: %q", got.ToRaw)
	}
}

func TestParseReader_RecordsCCAndDecodesMIME(t *testing.T) {
	raw := "From: =?UTF-8?B?QWxpY2UgU21pdGg=?= <alice@example.com>\r\n" +
		"To: =?UTF-8?B?Qm9iIEpvbmVz?= <bob@example.com>\r\n" +
		"Cc: =?UTF-8?B?Q2hhcmxpZSBCcm93bg==?= \x1b[2J<charlie@example.com>, Dave <dave@example.com>\r\n" +
		"Subject: MIME decoded test\r\n" +
		"\r\nbody\r\n"

	got := ParseReader(strings.NewReader(raw), "id1", "")
	if got == nil {
		t.Fatal("ParseReader returned nil")
	}
	if got.FromRaw != "Alice Smith <alice@example.com>" {
		t.Errorf("FromRaw = %q; want decoded MIME name", got.FromRaw)
	}
	if got.ToRaw != "Bob Jones <bob@example.com>" {
		t.Errorf("ToRaw = %q; want decoded MIME name", got.ToRaw)
	}
	if !strings.Contains(got.CcRaw, "Charlie Brown") || !strings.Contains(got.CcRaw, "Dave <dave@example.com>") {
		t.Errorf("CcRaw = %q; want Charlie Brown and Dave", got.CcRaw)
	}
	if strings.ContainsAny(got.CcRaw, "\x1b\x07") {
		t.Errorf("CcRaw contains escape sequence: %q", got.CcRaw)
	}
	if got.CcEmail != "charlie@example.com" {
		t.Errorf("CcEmail = %q; want charlie@example.com", got.CcEmail)
	}
}

// The recipient is recorded so a Sent-folder listing can show it in place of
// the sender; it is left empty when the message has no To header rather than
// given a placeholder, because most mail is not the user's.
func TestParseReader_RecordsRecipient(t *testing.T) {
	raw := "From: Me <me@example.com>\r\n" +
		"To: Bob <bob@example.com>, Cara <cara@example.com>\r\n" +
		"Subject: Hi\r\n" +
		"\r\nbody\r\n"

	got := ParseReader(strings.NewReader(raw), "id1", "")
	if got == nil {
		t.Fatal("ParseReader returned nil")
	}
	if got.ToRaw != "Bob <bob@example.com>, Cara <cara@example.com>" {
		t.Errorf("ToRaw = %q", got.ToRaw)
	}
	if got.ToEmail != "bob@example.com" {
		t.Errorf("ToEmail = %q; want the first recipient", got.ToEmail)
	}

	none := ParseReader(strings.NewReader("From: a@example.com\r\nSubject: no to\r\n\r\nbody"), "id2", "")
	if none == nil {
		t.Fatal("ParseReader returned nil for a message without To")
	}
	if none.ToRaw != "" || none.ToEmail != "" {
		t.Errorf("recipient not left empty: ToRaw=%q ToEmail=%q", none.ToRaw, none.ToEmail)
	}
}

// TestDisplayNames_DoubleEncodedNameCarriesNoEscapes: DecodeHeader strips a
// header once it is decoded, but net/mail decodes RFC 2047 words in a display
// name a second time, so a name encoded twice used to come out of
// FormatSender -- the message list's sender column -- as raw escape
// sequences that could retitle the terminal or hide text.
func TestDisplayNames_DoubleEncodedNameCarriesNoEscapes(t *testing.T) {
	inner := "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("Evil\x1b]0;pwned\x07\x1b[2JName")) + "?="
	outer := "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(inner)) + "?="
	raw := "From: " + outer + " <a@example.com>\r\n" +
		"To: " + outer + " <b@example.com>\r\n" +
		"Cc: " + outer + " <c@example.com>, Dave <d@example.com>\r\n" +
		"Subject: s\r\n\r\nbody\r\n"
	got := ParseReader(strings.NewReader(raw), "id1", "")
	if got == nil {
		t.Fatal("ParseReader returned nil")
	}
	name, addr := ParseSenderInfo(got.FromRaw)
	authored := *got
	authored.IsAuthored = true
	shown := map[string]string{
		"FormatSender":           FormatSender(got.FromRaw),
		"FormatSenderVerbose":    FormatSenderVerbose(got.FromRaw),
		"ParseSenderInfo name":   name,
		"ParseSenderInfo addr":   addr,
		"FormatRecipient":        FormatRecipient(got.ToRaw),
		"FormatRecipientVerbose": FormatRecipientVerbose(got.ToRaw),
		"FormatAddressListNames": FormatAddressListNames(nil, got.CcRaw),
		"SenderColumn":           got.SenderColumn(true),
		"SenderColumn authored":  authored.SenderColumn(true),
	}
	for what, s := range shown {
		if strings.ContainsAny(s, "\x1b\x07") {
			t.Errorf("%s = %q; still holds an escape byte", what, s)
		}
		if !strings.Contains(s, "Evil") && !strings.Contains(s, "@example.com") {
			t.Errorf("%s = %q; lost the name and the address", what, s)
		}
	}
}

// TestStripEscapeSequences_FastPathKeepsPlainText: the check that skips the
// regexes must not skip a string they would change, and must return one they
// would not change as it is.
func TestStripEscapeSequences_FastPathKeepsPlainText(t *testing.T) {
	cases := map[string]string{
		"plain":             "plain",
		"tab\tnl\ncr\r":     "tab\tnl\ncr\r",
		"עברית":             "עברית",
		"a\x1b[31mred":      "ared",
		"bell\x07":          "bell",
		"del\x7f":           "del",
		"nul\x00":           "nul",
		"\x1b]0;title\x07x": "x",
	}
	for in, want := range cases {
		if got := StripEscapeSequences(in); got != want {
			t.Errorf("StripEscapeSequences(%q) = %q, want %q", in, got, want)
		}
	}
}
