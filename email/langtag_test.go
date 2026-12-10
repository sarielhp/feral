package email

import "testing"

// RFC 2047 encoded words may carry a language tag after the charset
// ("=?UTF-8*en?Q?...?="). DecodeHeader must decode those too, as the
// net/mail name parser does; its encoded-word regex admits no '*', so a
// language-tagged subject or name comes back still encoded.
func TestDecodeHeaderLangTag(t *testing.T) {
	cases := map[string]string{
		"=?UTF-8*en?Q?J=C3=B6rg_M=C3=BCller?= <j@example.com>": "Jörg Müller <j@example.com>",
		"=?UTF-8*en?Q?Hello_world?=":                           "Hello world",
		"Re: =?UTF-8*fr?Q?caf=C3=A9?= open":                    "Re: café open",
	}
	for in, want := range cases {
		if got := DecodeHeader(nil, in); got != want {
			t.Errorf("DecodeHeader(%q) = %q, want %q", in, got, want)
		}
	}
}
