package verify

// SetBetweenReads has f run between the reads of the plane's configuration,
// until the test ends.
func SetBetweenReads(t interface{ Cleanup(func()) }, f func()) {
	betweenReads = f
	t.Cleanup(func() { betweenReads = func() {} })
}

// Size is how many bytes the chain takes in a report.
func (c Chain) Size() (int, error) { return c.size() }
