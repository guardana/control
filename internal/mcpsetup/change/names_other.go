//go:build !unix

package change

import "io/fs"

// oneName is false where the names of a file are not counted.
func oneName(fs.FileInfo) bool { return false }
