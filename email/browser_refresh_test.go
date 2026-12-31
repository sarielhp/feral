package email

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const refreshTag = `<meta http-equiv="refresh" content="0;url=https://tracker.example/read">`

// refreshHides are pages whose refresh a tokenizer does not see as a tag and
// a browser follows: checked in Firefox on 2026-12-21, which sent the request.
var refreshHides = []string{
	`<svg><style>` + refreshTag + `</style></svg>`,
	`<svg><title>` + refreshTag + `</title></svg>`,
	`<math><xmp>` + refreshTag + `</xmp></math>`,
	`<noscript>` + refreshTag + `</noscript>`,
	`<script>"<a title='"</script><svg><style>` + refreshTag + `</style></svg>`,
	`<svg><style><META HTTP-EQUIV = "&#114;efresh" content=0></style></svg>`,
	`<meta http-equiv="content-type" title='<svg>` + refreshTag + `'>`,
}

// hasRefresh reports whether a browser reading page would find a refresh,
// with scripting on or off, which decides how <noscript> is read.
func hasRefresh(t *testing.T, page string) bool {
	t.Helper()
	for _, scripting := range []bool{true, false} {
		root, err := html.ParseWithOptions(strings.NewReader(page), html.ParseOptionEnableScripting(scripting))
		if err != nil {
			t.Skip(err)
		}
		for n := range root.Descendants() {
			for _, a := range n.Attr {
				if n.Data == "meta" && a.Key == "http-equiv" && strings.EqualFold(strings.TrimSpace(a.Val), "refresh") {
					return true
				}
			}
		}
	}
	return false
}

func TestForBrowserLeavesNoHiddenRefresh(t *testing.T) {
	for _, page := range refreshHides {
		if out := ForBrowser(page); hasRefresh(t, out) {
			t.Errorf("a refresh survives in %q", out)
		}
	}
}

// TestForBrowserKeepsWhatIsRead: text that speaks of http-equiv still reads the
// same, and a meta that declares the character set still works.
func TestForBrowserKeepsWhatIsRead(t *testing.T) {
	const charset = `<meta http-equiv="Content-Type" content="text/html; charset=utf-8">`
	out := ForBrowser(charset + `<p title="http-equiv">Set http-equiv today.</p>`)
	if !strings.Contains(out, charset) {
		t.Errorf("the charset declaration is gone from %q", out)
	}
	root, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	for n := range root.Descendants() {
		if n.Data == "p" && (n.FirstChild.Data != "Set http-equiv today." || n.Attr[0].Val != "http-equiv") {
			t.Errorf("the paragraph now reads %q, title %q", n.FirstChild.Data, n.Attr[0].Val)
		}
	}
}

// FuzzForBrowserRefresh: whatever the page, a browser finds no refresh in it.
func FuzzForBrowserRefresh(f *testing.F) {
	for _, page := range refreshHides {
		f.Add(page)
	}
	f.Fuzz(func(t *testing.T, page string) {
		if out := ForBrowser(page); hasRefresh(t, out) {
			t.Errorf("a refresh survives in %q", out)
		}
	})
}
