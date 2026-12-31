package sieve

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
)

func fuzzAllowedSieveLine(line string) bool {
	if line == "" || line == "{" || line == "}" || line == "    stop;" {
		return true
	}
	for _, prefix := range []string{"#", "require ", "if ", `    fileinto "`} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func fuzzBalancedSieveQuotes(line string) bool {
	quotes := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '"':
			quotes++
		}
	}
	return quotes%2 == 0
}

func FuzzSieveGenerateNoInjection(f *testing.F) {
	seeds := []struct{ sender, subject, label, list string }{
		{"alice@example.com", "", "Receipts", ""},
		{"", "Weekly * report", "News", ""},
		{"example.com", "", "Domain", ""},
		{"@example.com", "", "AtDomain", ""},
		{"*@example.com", "", "StarDomain", ""},
		{"", `?*\"`, "Glob", ""},
		{"foo\"\nredirect \"evil@x\"; #", "", "Evil", ""},
		{"foo\r\nredirect", "", "CRLF", ""},
		{"foo\x00\x07\x1b\x7f", "bar\x00", "ctrl", ""},
		{"שלום@example.com", "", "שלום", ""},
		{"alice@example.com", "", "", "ListOnly"},
	}
	for _, s := range seeds {
		f.Add(s.sender, s.subject, s.label, s.list)
	}
	f.Fuzz(func(t *testing.T, sender, subject, label, list string) {
		rules := []cfg_acc.Rule{{Sender: sender, Subject: subject, Label: label, List: list}}
		script := generateSieveScript(rules)
		for _, r := range script {
			if (r < 0x20 && r != '\n') || r == 0x7f {
				t.Fatalf("control character %U in generated script: %q", r, script)
			}
		}
		for _, line := range strings.Split(script, "\n") {
			if !fuzzAllowedSieveLine(line) {
				t.Fatalf("unexpected Sieve line %q in script:\n%s", line, script)
			}
			if !strings.HasPrefix(line, "if ") && !strings.HasPrefix(line, `    fileinto "`) {
				continue
			}
			if !fuzzBalancedSieveQuotes(line) {
				t.Fatalf("unbalanced quotes in Sieve line %q", line)
			}
		}
	})
}
