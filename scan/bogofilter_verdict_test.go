package scan

import (
	"testing"

	"github.com/sarielhp/feral/bogofiltertest"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
)

// installBogofilterOutput puts a bogofilter on PATH that answers -v with
// output, and accepts every other invocation.
func installBogofilterOutput(t *testing.T, output string) {
	t.Helper()
	bogofiltertest.Install(t, "#!/bin/sh\nwhile read -r _; do :; done\n"+
		"if [ \"$1\" = \"-v\" ]; then printf '%s\\n' '"+output+"'; fi\nexit 0\n")
}

// Bogofilter's own verdict token decides spam, not a 0.5 cutoff on the
// spamicity: "Unsure" (0.52 on an unknown token) is not spam.
func TestClassifyWithBogofilterVerdictToken(t *testing.T) {
	cases := []struct {
		name   string
		output string
		isSpam bool
	}{
		{
			name:   "unsure at 0.52 is not spam",
			output: "X-Bogosity: Unsure, tests=bogofilter, spamicity=0.520000, version=1.6.2",
			isSpam: false,
		},
		{
			name:   "ham with a high score is not spam",
			output: "X-Bogosity: Ham, tests=bogofilter, spamicity=0.990000",
			isSpam: false,
		},
		{
			name:   "spam is spam",
			output: "X-Bogosity: Spam, tests=bogofilter, spamicity=0.990000",
			isSpam: true,
		},
		{
			name:   "the word Spam elsewhere does not make ham spam",
			output: "X-Bogosity: Ham, tests=bogofilter, spamicity=0.010000\nX-Note: Spam is a word",
			isSpam: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installBogofilterOutput(t, tc.output)
			res, err := classifyWithBogofilter([]byte("Subject: test\r\n\r\nbody"))
			if err != nil {
				t.Fatalf("classifyWithBogofilter: %v", err)
			}
			if res.IsSpam != tc.isSpam {
				t.Errorf("IsSpam = %v, want %v (%s)", res.IsSpam, tc.isSpam, res.Description)
			}
		})
	}
}

// A configured score_threshold replaces bogofilter's own verdict in both
// directions: an Unsure message over the threshold is spam, and a Spam
// message under it is not.
func TestContentChecksThresholdOverridesVerdict(t *testing.T) {
	threshold := &cfg_g.Config{Policy: cfg_g.Policy{ScoreThreshold: 0.5}}
	unsure := ClassifierResult{Score: 0.52, IsSpam: false, Description: "Unsure"}
	if got := contentChecks(heuristicResult{}, unsure, threshold); got&msg.CheckBogofilter == 0 {
		t.Errorf("unsure at 0.52 with threshold 0.5 did not set CheckBogofilter: %v", got)
	}
	spam := ClassifierResult{Score: 0.10, IsSpam: true, Description: "Spam"}
	if got := contentChecks(heuristicResult{}, spam, threshold); got&msg.CheckBogofilter != 0 {
		t.Errorf("spam at 0.10 with threshold 0.5 set CheckBogofilter: %v", got)
	}
	if got := contentChecks(heuristicResult{}, spam, &cfg_g.Config{}); got&msg.CheckBogofilter == 0 {
		t.Errorf("Spam verdict without a threshold did not set CheckBogofilter: %v", got)
	}
	if got := contentChecks(heuristicResult{}, unsure, &cfg_g.Config{}); got&msg.CheckBogofilter != 0 {
		t.Errorf("Unsure verdict without a threshold set CheckBogofilter: %v", got)
	}
}
