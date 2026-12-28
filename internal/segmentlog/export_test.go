package segmentlog

import "testing"

// LowerSegmentBound is lowerSegmentBound for a test outside the package, which
// may import what imports it.
var LowerSegmentBound = lowerSegmentBound

// lowerSegmentBound lowers the kind's segment bound to n until the test ends.
func lowerSegmentBound(t *testing.T, n int) {
	t.Helper()
	was := maxSegments
	maxSegments = n
	t.Cleanup(func() { maxSegments = was })
}
