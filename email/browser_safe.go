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

var httpEquivRE = regexp.MustCompile(`(?i)http-equiv`)

// stripMetaRefresh removes <meta http-equiv="refresh" ...> tags using an HTML5
// tokenizer so HTML character references (e.g. &#114;efresh) and '>' inside
// quoted attributes cannot bypass removal.
//
// A tokenizer does not see every tag a browser does: it reads the inside of
// <style> as text, while a browser inside <svg> reads tags there, and a page
// can be built so that no way of reading it in advance is the browser's. A
// refresh hidden like that reached the browser and told the sender that the
// message was read. So an http-equiv anywhere but as an attribute of a <meta>
// understood here is written http&#45;equiv: the same to a reader, in text and
// in a value, and never the name of an attribute, where no reference is
// decoded.
func stripMetaRefresh(htmlDoc string) string {
	z := html.NewTokenizer(strings.NewReader(htmlDoc))
	var out strings.Builder
	out.Grow(len(htmlDoc))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		raw := string(z.Raw())
		equiv := ""
		if tt == html.StartTagToken || tt == html.SelfClosingTagToken {
			equiv = metaHTTPEquiv(z)
		}
		switch {
		case strings.EqualFold(strings.TrimSpace(equiv), "refresh"):
		case equiv != "" && len(httpEquivRE.FindAllStringIndex(raw, 2)) == 1:
			out.WriteString(raw)
		default:
			out.WriteString(httpEquivRE.ReplaceAllStringFunc(raw, func(name string) string {
				return strings.Replace(name, "-", "&#45;", 1)
			}))
		}
	}
	return out.String()
}

// metaHTTPEquiv is the http-equiv of a <meta> tag, which is "refresh" if any
// of several is, or "" for one without it and for any other tag.
func metaHTTPEquiv(z *html.Tokenizer) string {
	name, more := z.TagName()
	if string(name) != "meta" {
		return ""
	}
	equiv := ""
	for more {
		var key, val []byte
		key, val, more = z.TagAttr()
		if string(key) != "http-equiv" {
			continue
		}
		equiv = string(val)
		if strings.EqualFold(strings.TrimSpace(equiv), "refresh") {
			break
		}
	}
	return equiv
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
