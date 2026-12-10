package email

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// browserPolicy is the Content-Security-Policy a message page opens under.
// It loads nothing from the network and runs no script: inline styles and
// images embedded as data: stay, so the message still looks like itself.
//
// A message opened in the browser used to be the sender's HTML verbatim, so
// its remote images -- tracking pixels among them -- loaded and told the
// sender when it was read and from where, and its scripts ran.
const browserPolicy = "default-src 'none'; img-src data: cid:; style-src 'unsafe-inline' data:; " +
	"font-src data:; media-src data:; form-action 'none'; base-uri 'none'"

var doctypeRE = regexp.MustCompile(`(?i)^\s*<!doctype[^>]*>`)

// stripMetaRefresh removes <meta http-equiv="refresh" ...> tags using an HTML5
// tokenizer so HTML character references (e.g. &#114;efresh) and '>' inside
// quoted attributes cannot bypass removal.
func stripMetaRefresh(htmlDoc string) string {
	z := html.NewTokenizer(strings.NewReader(htmlDoc))
	var out strings.Builder
	out.Grow(len(htmlDoc))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		raw := z.Raw()
		if tt == html.StartTagToken || tt == html.SelfClosingTagToken {
			if isMetaRefreshToken(z) {
				continue
			}
		}
		out.Write(raw)
	}
	return out.String()
}

func isMetaRefreshToken(z *html.Tokenizer) bool {
	name, hasAttr := z.TagName()
	if string(name) != "meta" || !hasAttr {
		return false
	}
	for {
		key, val, more := z.TagAttr()
		if string(key) == "http-equiv" && strings.EqualFold(strings.TrimSpace(string(val)), "refresh") {
			return true
		}
		if !more {
			return false
		}
	}
}

// ForBrowser prepares a message's HTML for a browser: the policy goes first,
// after any doctype (before it, the page would render in quirks mode), and
// meta refreshes are removed. Policies only add up, so one in the message
// cannot loosen this one.
func ForBrowser(htmlDoc string) string {
	htmlDoc = stripMetaRefresh(htmlDoc)
	meta := `<meta http-equiv="Content-Security-Policy" content="` + browserPolicy + `">` + "\n"
	if loc := doctypeRE.FindStringIndex(htmlDoc); loc != nil {
		return htmlDoc[:loc[1]] + "\n" + meta + strings.TrimLeft(htmlDoc[loc[1]:], "\n")
	}
	return meta + htmlDoc
}
