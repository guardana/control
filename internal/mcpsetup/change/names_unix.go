//go:build unix

package change

import (
	"io/fs"
	"syscall"
)

// oneName reports whether the file is known to have exactly one name.
func oneName(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st != nil && st.Nlink == 1
}
