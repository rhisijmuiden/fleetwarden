package agent

import "testing"

func TestPSQuote(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                    "'plain'",
		"it's":                     "'it''s'",
		"x\u2019 $(whoami) \u2019": "'x\u2019\u2019 $(whoami) \u2019\u2019'",
		"\u2018\u201A\u201B":       "'\u2018\u2018\u201A\u201A\u201B\u201B'",
	} {
		if got := psQuote(in); got != want {
			t.Errorf("psQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
