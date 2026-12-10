package email

import (
	"mime"
	"net/mail"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"

	"github.com/sarielhp/feral/unicodetest"
)

// The people are invented and their addresses reserved (unicodetest). A
// reply showed a name's encoded form ("=?UTF-8?Q?...?=") in its To and Cc,
// and net/mail's own parser refuses ISO-8859-2, so such a header lost every
// address in it.

var zuzic = unicodetest.Zuzic

// headerForms are the ways one address arrives in a header: encoded as Q or B
// in UTF-8, encoded in ISO-8859-2 (the Croatian legacy charset), raw UTF-8,
// and quoted.
func headerForms(t *testing.T, p unicodetest.Person) map[string]string {
	t.Helper()
	latin2, err := charmap.ISO8859_2.NewEncoder().String(p.Name)
	if err != nil {
		t.Fatalf("%q in ISO-8859-2: %v", p.Name, err)
	}
	at := " <" + p.Email + ">"
	return map[string]string{
		"utf-8 q":      mime.QEncoding.Encode("UTF-8", p.Name) + at,
		"utf-8 b":      mime.BEncoding.Encode("UTF-8", p.Name) + at,
		"iso-8859-2":   mime.QEncoding.Encode("ISO-8859-2", latin2) + at,
		"raw utf-8":    p.Name + at,
		"quoted utf-8": `"` + p.Name + `"` + at,
	}
}

func TestDisplayAddressList_DecodesEveryForm(t *testing.T) {
	for form, hdr := range headerForms(t, zuzic) {
		if got := DisplayAddressList(hdr); got != zuzic.Address() {
			t.Errorf("%s: DisplayAddressList(%q) = %q, want %q", form, hdr, got, zuzic.Address())
		}
	}
}

// Every name of the set comes back from its encoded form as written.
func TestDisplayAddressList_EveryNameRoundTrips(t *testing.T) {
	for _, p := range append(unicodetest.People, unicodetest.Specials...) {
		want := FormatAddress(p.Name, p.Email)
		for _, enc := range []mime.WordEncoder{mime.QEncoding, mime.BEncoding} {
			hdr := enc.Encode("UTF-8", p.Name) + " <" + p.Email + ">"
			if got := DisplayAddressList(hdr); got != want {
				t.Errorf("%s (%s): DisplayAddressList(%q) = %q, want %q", p.Name, p.Stress, hdr, got, want)
			}
		}
	}
}

// A comma inside an encoded name belongs to the name: decoding the header
// before parsing it split "Žužić, Đurđica" into two broken recipients.
func TestDisplayAddressList_KeepsAnEncodedCommaInTheName(t *testing.T) {
	comma := unicodetest.Specials[0]
	other := unicodetest.People[2]
	want := FormatAddress(comma.Name, comma.Email) + ", " + FormatAddress(other.Name, other.Email)
	for form, hdr := range headerForms(t, comma) {
		if form == "raw utf-8" { // a bare comma separates: that form cannot hold one
			continue
		}
		list := hdr + ", " + mime.QEncoding.Encode("UTF-8", other.Name) + " <" + other.Email + ">"
		if got := DisplayAddressList(list); got != want {
			t.Errorf("%s: DisplayAddressList = %q, want %q", form, got, want)
		}
		if got := ParseRecipientList(nil, list); len(got) != 2 || got[0].Name != comma.Name {
			t.Errorf("%s: ParseRecipientList = %+v, want two recipients, the first %q", form, got, comma.Name)
		}
	}
}

func TestReplyRecipients_ShowTheNameNotItsEncoding(t *testing.T) {
	cc1, cc2 := unicodetest.People[3], unicodetest.People[9]
	for form, hdr := range headerForms(t, zuzic) {
		raw := "From: " + hdr + "\r\n" +
			"To: Me <me@example.com>, " + mime.QEncoding.Encode("UTF-8", cc1.Name) + " <" + cc1.Email + ">\r\n" +
			"Cc: " + mime.BEncoding.Encode("UTF-8", cc2.Name) + " <" + cc2.Email + ">\r\n" +
			"Subject: hi\r\nMessage-ID: <m@example.com>\r\n\r\nbody\r\n"
		orig, err := mail.ReadMessage(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		d := BuildReplyDetails(orig, OwnSet("me@example.com"), true, false)
		if d.To != zuzic.Address() {
			t.Errorf("%s: reply To = %q, want %q", form, d.To, zuzic.Address())
		}
		wantCc := []string{cc1.Address(), cc2.Address()}
		if strings.Join(d.Cc, "|") != strings.Join(wantCc, "|") {
			t.Errorf("%s: reply Cc = %q, want %q", form, d.Cc, wantCc)
		}
	}
}

// A reply's group Cc leaves out its To even when the To is the display form
// and holds several addresses (a reply to one's own mail).
func TestBuildGroupReplyCC_ExcludesEveryAddressOfTheTo(t *testing.T) {
	other := unicodetest.People[13]
	raw := "From: Me <me@example.com>\r\n" +
		"To: " + mime.QEncoding.Encode("UTF-8", zuzic.Name) + " <" + zuzic.Email + ">, " + other.Address() + "\r\n" +
		"Cc: Carol <carol@example.com>\r\n\r\nbody\r\n"
	orig, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	cc := BuildGroupReplyCC(orig, zuzic.Address()+", "+other.Address(), OwnSet("me@example.com"))
	if strings.Join(cc, "|") != "Carol <carol@example.com>" {
		t.Fatalf("Cc = %q, want only Carol", cc)
	}
}

// What goes on the wire: every header ASCII, each name RFC 2047-encoded, and
// a parser reading it back gets each name of the set as written.
func TestBuild_EncodesNonASCIINamesInAddressHeaders(t *testing.T) {
	var to []string
	for _, p := range append(unicodetest.People, unicodetest.Specials...) {
		to = append(to, FormatAddress(p.Name, p.Email))
	}
	from := FormatAddress(unicodetest.People[6].Name, unicodetest.People[6].Email)
	c := &ComposeMessage{
		From:    from,
		To:      strings.Join(to, ", "),
		Cc:      FormatAddress(unicodetest.Specials[1].Name, unicodetest.Specials[1].Email),
		Bcc:     "plain@example.com",
		Subject: "x",
		Body:    "b",
	}
	built, err := c.Build()
	if err != nil {
		t.Fatal(err)
	}
	if isNonASCII(string(built.Headers)) {
		t.Fatalf("headers carry raw non-ASCII:\n%s", built.Headers)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(built.Bytes())))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"From": from,
		"To":   strings.Join(to, ", "),
		"Cc":   FormatAddress(unicodetest.Specials[1].Name, unicodetest.Specials[1].Email),
		"Bcc":  "plain@example.com",
	}
	for h, w := range want {
		if got := DisplayAddressList(msg.Header.Get(h)); got != w {
			t.Errorf("%s read back = %q, want %q", h, got, w)
		}
	}
}

// An ASCII list is sent as typed, and an entry that does not parse is kept
// rather than rewritten into something the user did not write.
func TestEncodeAddressList_LeavesWhatItCannotImprove(t *testing.T) {
	for _, in := range []string{
		"Bob <bob@example.com>, carol@example.com",
		`"Doe, Alice" <alice@example.com>`,
	} {
		if got := EncodeAddressList(in); got != in {
			t.Errorf("EncodeAddressList(%q) = %q, want it unchanged", in, got)
		}
	}
	got := EncodeAddressList(zuzic.Address() + ", not an address <<")
	if !strings.HasSuffix(got, ", not an address <<") || !strings.HasPrefix(got, "=?utf-8?") {
		t.Errorf("EncodeAddressList = %q, want the good entry encoded and the bad one kept", got)
	}
}

// A resumed draft shows its recipients as they were typed, not encoded.
func TestParseRFC822ToCompose_ShowsDecodedRecipients(t *testing.T) {
	comma := unicodetest.Specials[0]
	c := &ComposeMessage{From: "Me <me@example.com>", To: FormatAddress(comma.Name, comma.Email), Subject: "x", Body: "b"}
	raw, err := c.BuildRFC822()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseRFC822ToCompose(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back.To != c.To {
		t.Fatalf("resumed To = %q, want %q", back.To, c.To)
	}
}

// The listing's sender: a name from any charset, and the address beside it.
func TestParseEmailAddress_AndSenderAcrossCharsets(t *testing.T) {
	for form, hdr := range headerForms(t, zuzic) {
		if got := ParseEmailAddress(hdr); got != zuzic.Email {
			t.Errorf("%s: ParseEmailAddress = %q", form, got)
		}
		e := ParseReader(strings.NewReader("From: "+hdr+"\r\nSubject: s\r\n\r\nb\r\n"), "id", "")
		if got := FormatSender(e.FromRaw); got != zuzic.Name {
			t.Errorf("%s: FormatSender(FromRaw %q) = %q", form, e.FromRaw, got)
		}
	}
	comma := unicodetest.Specials[0]
	e := ParseReader(strings.NewReader("From: "+mime.QEncoding.Encode("UTF-8", comma.Name)+" <"+comma.Email+">\r\nSubject: s\r\n\r\nb\r\n"), "id", "")
	if got := FormatSender(e.FromRaw); got != comma.Name {
		t.Errorf("a name with a comma: FormatSender = %q, want %q", got, comma.Name)
	}
}

// A reply's subject and its "... wrote:" line decode a header in any
// charset: DecDecode had no charset reader, so an ISO-8859-2 subject came
// back as "Re: =?ISO-8859-2?Q?...?=".
func TestBuildReplyDetails_DecodesSubjectAndQuoteInAnyCharset(t *testing.T) {
	forms := headerForms(t, zuzic)
	latin2, _ := charmap.ISO8859_2.NewEncoder().String("Žužić")
	raw := "From: " + forms["iso-8859-2"] + "\r\n" +
		"Subject: " + mime.QEncoding.Encode("ISO-8859-2", latin2) + "\r\nDate: Mon, 1 Jan 2024 00:00:00 +0000\r\n\r\nbody\r\n"
	orig, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	d := BuildReplyDetails(orig, nil, false, false)
	if d.Subject != "Re: Žužić" {
		t.Errorf("Subject = %q, want Re: Žužić", d.Subject)
	}
	if !strings.Contains(d.QuotedBody, zuzic.Address()+" wrote:") {
		t.Errorf("quote line = %q, want the sender decoded", strings.SplitN(d.QuotedBody, "\n", 2)[0])
	}
}

// An attachment's name given as an encoded word is decoded in any charset.
func TestExtractAttachments_DecodesAnEncodedNameInAnyCharset(t *testing.T) {
	latin2, _ := charmap.ISO8859_2.NewEncoder().String("Žužić.pdf")
	raw := "From: a@example.com\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain\r\n\r\nhi\r\n" +
		"--b\r\nContent-Type: application/pdf\r\n" +
		"Content-Disposition: attachment; filename=\"" + mime.QEncoding.Encode("ISO-8859-2", latin2) + "\"\r\n\r\nPDF\r\n--b--\r\n"
	atts, err := ExtractAttachments([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(atts) != 1 || atts[0].Filename != "Žužić.pdf" {
		t.Fatalf("attachments = %+v, want one named Žužić.pdf", atts)
	}
}

// An attachment named in any script, or with a quote, comes back from a sent
// message with the name it was given, and the headers stay ASCII: the name was
// written with Go's %q, which is not MIME quoting and sent non-ASCII raw.
func TestBuild_AttachmentNamesRoundTrip(t *testing.T) {
	var atts []Attachment
	for _, p := range append(unicodetest.People, unicodetest.Specials...) {
		atts = append(atts, Attachment{Filename: p.Name + ".pdf", ContentType: "application/pdf", Data: []byte("%PDF")})
	}
	atts = append(atts, Attachment{Filename: "plain.txt", ContentType: "text/plain; charset=utf-8", Data: []byte("x")})
	c := &ComposeMessage{From: "Me <me@example.com>", To: "you@example.com", Subject: "files", Body: "b", Attachments: atts}
	raw, err := c.BuildRFC822()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if strings.HasPrefix(line, "Content-") && isNonASCII(line) {
			t.Errorf("raw non-ASCII in a part header: %q", line)
		}
	}
	got, err := ExtractAttachments(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(atts) {
		t.Fatalf("%d attachments back, want %d", len(got), len(atts))
	}
	for i := range atts {
		if got[i].Filename != atts[i].Filename {
			t.Errorf("attachment %d came back as %q, want %q", i, got[i].Filename, atts[i].Filename)
		}
	}
}

// A group of no one is shown as written, not as an empty field: a Sent
// listing shows it as the recipient.
func TestDisplayAddressList_EmptyGroupShowsAsWritten(t *testing.T) {
	if got := DisplayAddressList("undisclosed-recipients:;"); got != "undisclosed-recipients:;" {
		t.Fatalf("DisplayAddressList = %q", got)
	}
}
