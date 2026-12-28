package segmentlog

import (
	"fmt"
	"strconv"
	"unicode/utf8"
)

// maxQuotedBytes bounds how much of a tenant, a project or a kind a refusal
// repeats. An escape prints at most three times the bytes of the character
// an identifier holds, so a refusal naming two values stays under 1 KiB.
const maxQuotedBytes = 128

// QuoteCut is an identifier a log's manifest or its lines hold as a refusal
// repeats it: whole in Go quotes, or cut with the count of what is left out,
// for the packages that keep their records in such a log.
func QuoteCut(s string) string { return quoted(s) }

// quoted is s in Go quotes, cut before the character that would pass
// maxQuotedBytes and followed by how many bytes were left out. A manifest
// bounds none of its identifiers but by its own size.
func quoted(s string) string {
	if len(s) <= maxQuotedBytes {
		return strconv.Quote(s)
	}
	cut := maxQuotedBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return fmt.Sprintf("%s (truncated, %d more byte(s))", strconv.Quote(s[:cut]), len(s)-cut)
}
