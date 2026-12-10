package cfg_g

import (
	"errors"
	"strings"
)

// ErrUnterminatedQuote is SplitCommandLine's answer to a line whose quote is
// never closed, or that ends in a lone backslash.
var ErrUnterminatedQuote = errors.New("unterminated quote or trailing backslash")

// SplitCommandLine splits a command line the way a POSIX shell splits words,
// and nothing more: blanks separate words, '...' keeps everything literally,
// "..." keeps everything but a backslash before " or \, and a backslash
// outside quotes keeps the next character. No variable, glob or ~ is
// expanded, because the words go to exec, not to a shell. It is how
// `config set editor "emacs -nw"` becomes a program and its arguments.
func SplitCommandLine(line string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case ' ', '\t', '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case '\'':
			end := indexRune(runes, i+1, '\'')
			if end < 0 {
				return nil, ErrUnterminatedQuote
			}
			cur.WriteString(string(runes[i+1 : end]))
			i, inWord = end, true
		case '"':
			end, err := readDoubleQuoted(runes, i+1, &cur)
			if err != nil {
				return nil, err
			}
			i, inWord = end, true
		case '\\':
			if i+1 >= len(runes) {
				return nil, ErrUnterminatedQuote
			}
			i++
			cur.WriteRune(runes[i])
			inWord = true
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// readDoubleQuoted copies the inside of a "..." starting at runes[start] into
// cur and returns the index of the closing quote.
func readDoubleQuoted(runes []rune, start int, cur *strings.Builder) (int, error) {
	for i := start; i < len(runes); i++ {
		switch r := runes[i]; {
		case r == '"':
			return i, nil
		case r == '\\' && i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\'):
			i++
			cur.WriteRune(runes[i])
		default:
			cur.WriteRune(r)
		}
	}
	return 0, ErrUnterminatedQuote
}

func indexRune(runes []rune, start int, want rune) int {
	for i := start; i < len(runes); i++ {
		if runes[i] == want {
			return i
		}
	}
	return -1
}

// JoinCommandLine is SplitCommandLine's inverse: each word as is when it
// needs no quoting, else in single quotes, so the line splits back into the
// same words.
func JoinCommandLine(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = quoteWord(w)
	}
	return strings.Join(quoted, " ")
}

func quoteWord(w string) string {
	if w != "" && !strings.ContainsAny(w, " \t\n'\"\\$`*?[]{}()<>|&;#~!") {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}
