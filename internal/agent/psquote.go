package agent

import "strings"

// PowerShell takes the typographic single quotes (U+2018 to U+201B) as
// quotes too, so all of them are doubled.
var psQuoteReplacer = strings.NewReplacer("'", "''", "\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019", "\u201A", "\u201A\u201A", "\u201B", "\u201B\u201B")

// psQuote makes s a single-quoted PowerShell string.
func psQuote(s string) string { return "'" + psQuoteReplacer.Replace(s) + "'" }
