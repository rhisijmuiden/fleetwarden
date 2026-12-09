package reports

import "testing"

func TestSanitizeCSV(t *testing.T) {
	cases := map[string]string{
		"":                     "",
		"Firefox":              "Firefox",
		"-5":                   "-5",
		"-1.25":                "-1.25",
		"-":                    "'-",
		"-1+cmd|' /C calc'!A0": "'-1+cmd|' /C calc'!A0",
		"-1+HYPERLINK(\"x\")":  "'-1+HYPERLINK(\"x\")",
		"-abc":                 "'-abc",
		"=1+1":                 "'=1+1",
		"+1":                   "'+1",
		"@SUM(A1)":             "'@SUM(A1)",
		"\tx":                  "'\tx",
		"\r=1":                 "'\r=1",
		"\n=1":                 "'\n=1",
		"  =1+1":               "'  =1+1",
		"  -1+1":               "'  -1+1",
		"  -5":                 "  -5",
		"  hello":              "  hello",
		"a=b":                  "a=b",
	}
	for in, want := range cases {
		if got := sanitizeCSV([]string{in})[0]; got != want {
			t.Errorf("sanitizeCSV(%q) = %q, want %q", in, got, want)
		}
	}
}
