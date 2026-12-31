package email

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sarielhp/feral/unicodetest"
)

func TestGuessSubject(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		files []string
		want  string
	}{
		{"file alone", "", []string{"lower_bound.pdf"}, "lower_bound.pdf"},
		{"file with a line", "See attached.\n", []string{"notes.md"}, "notes.md"},
		{"file with a greeting and sign-off", "Hi,\n\nHere it is.\n\nBest,\nS\n", []string{"draft-v2.tex"}, "draft-v2.tex"},
		{"two files that fit", "", []string{"paper.pdf", "paper.tex"}, "paper.pdf, paper.tex"},
		{"many files", "", []string{"chapter-one-introduction.pdf", "chapter-two-background.pdf", "chapter-three.pdf"},
			"chapter-one-introduction.pdf (+2 more)"},
		{"file name control characters", "", []string{"evil\nSubject: x.pdf"}, "evil Subject: x.pdf"},
		{"file with real text", "Attached is the latest version of the lower bound, with the gap in Lemma 3 fixed.\n",
			[]string{"lb.pdf"}, "Attached is the latest version of the lower bound, with..."},
		{"zoom link", "https://example.zoom.us/j/123456789?pwd=abc\n", nil, "Zoom link"},
		{"zoom invitation", "Join Zoom Meeting\nhttps://example.zoom.us/j/123456789\n\nMeeting ID: 123 456 789\nPasscode: 4242\n", nil, "Zoom link"},
		{"google redirect to zoom", "https://www.google.com/url?q=https://example.zoom.us/j/1&sa=D\n", nil, "Zoom link"},
		{"meet link", "https://meet.google.com/abc-defg-hij\n", nil, "Google Meet link"},
		{"bare link", "https://www.example.org/papers/2026/frechet/\n--S\n", nil, "Link: example.org/papers/2026/frechet"},
		{"link with a word", "Link\nhttps://example.org/talk.pdf\n", nil, "Link: example.org/talk.pdf"},
		{"long link path", "https://example.org/a/very/long/path/that/goes/on/and/on/for/a/while/index.html\n", nil,
			"Link: example.org/a/very/long/path/that/goes/on/and/on/fo..."},
		{"link inside prose", "I wrote up the proof, it is at https://example.org/proof.pdf and needs a check.\n", nil,
			"I wrote up the proof, it is at example.org and needs a check"},
		{"first sentence", "Should we try and meet tomorrow? I am free after two.\n", nil, "Should we try and meet tomorrow?"},
		{"greeting line dropped", "Hi Dana,\n\nThe homework is up. Please check it.\n", nil, "The homework is up"},
		{"inline greeting dropped", "Hi Dana, the homework is up.\n", nil, "The homework is up"},
		{"greeting-like start kept", "Hey can you send me the slides?\n", nil, "Hey can you send me the slides?"},
		{"openers dropped", "Thanks for the comments. I hope you are doing well... The new draft fixes Lemma 2.\n", nil,
			"The new draft fixes Lemma 2"},
		{"btw dropped", "BTW, the deadline moved to Friday.\n", nil, "The deadline moved to Friday"},
		{"politeness dropped", "Could you please send me the reviews?\n", nil, "Send me the reviews?"},
		{"ellipsis trimmed", "Test...\n", nil, "Test"},
		{"leading ellipsis", "...happy birthday...\n", nil, "Happy birthday"},
		{"bullet dropped", "- the room changed to B12\n", nil, "The room changed to B12"},
		{"quote not read", "Sounds good.\n\nOn Mon, Dec 1, 2026, Dana wrote:\n> Lunch at noon?\n", nil, "Sounds good"},
		{"quote prefix not read", "> Lunch at noon?\n", nil, ""},
		{"signature not read", "-- \nDana Example\nProfessor\n", nil, ""},
		{"sign-off ends the text", "Running late.\nThanks,\nDana\n", nil, "Running late"},
		{"thanks alone is the message", "Thanks!\n", nil, "Thanks!"},
		{"nothing", "", nil, ""},
		{"only punctuation", "..\n", nil, ""},
		{"long sentence cut at a word", "I got interested in trying to simplify the triangulation algorithm with an AI and it went surprisingly well.\n", nil,
			"I got interested in trying to simplify the triangulation..."},
		{"hebrew", "הטיוטה מוכנה לקריאה.\n", nil, "הטיוטה מוכנה לקריאה"},
		{"empty body falls back to files", "..\n", []string{"x.pdf"}, "x.pdf"},
		{"thanks clause ends at its comma", "Thanks for the draft, I will look at it tomorrow", nil, "I will look at it tomorrow"},
		{"thanks clause then a question", "Thanks for sending the slides, can we meet on Monday?", nil, "Can we meet on Monday?"},
		{"thanks is the sentence", "Thanks for dinner last night!", nil, "Thanks for dinner last night!"},
		{"title does not end the sentence", "Dr. Smith will visit on Monday. Please book a room.", nil, "Dr. Smith will visit on Monday"},
		{"cut keeps a letter's accent", strings.Repeat("e\u0301", 40), nil, "E\u0301" + strings.Repeat("e\u0301", 27) + "..."},
		{"crlf", "Hi,\r\n\r\nThe room changed.\r\n", nil, "The room changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GuessSubject(tc.body, tc.files); got != tc.want {
				t.Errorf("GuessSubject(%q, %q) = %q, want %q", tc.body, tc.files, got, tc.want)
			}
		})
	}
}

// A greeting is dropped whatever script the name is written in, its
// diacritics decomposed or not, so the subject is the message.
func TestGuessSubjectDropsGreetingsInAnyScript(t *testing.T) {
	for _, p := range append(unicodetest.People, unicodetest.Specials...) {
		first := strings.Fields(strings.ReplaceAll(p.Name, ",", ""))[0]
		body := "Hi " + first + ",\n\nThe draft is ready for review.\n"
		if got := GuessSubject(body, nil); got != "The draft is ready for review" {
			t.Errorf("%s: GuessSubject = %q, want the sentence after the greeting", p.Stress, got)
		}
	}
}

// A guessed subject is a header: one line, at most guessSubjectMax runes,
// never cut inside a character.
func TestGuessSubjectIsOneBoundedLine(t *testing.T) {
	bodies := []string{
		strings.Repeat("日本語の文章はスペースなしで続きます", 6) + "。\n",
		strings.Repeat("Žužić ", 30) + "\n",
		strings.Repeat("👩‍💻", 50) + "\n",
		strings.Repeat("a", 500) + "\n",
	}
	for _, body := range bodies {
		got := GuessSubject(body, nil)
		if !utf8.ValidString(got) || strings.ContainsAny(got, "\r\n") || utf8.RuneCountInString(got) > guessSubjectMax {
			t.Errorf("GuessSubject(%.20q...) = %q: want one valid line of at most %d runes", body, got, guessSubjectMax)
		}
	}
}
