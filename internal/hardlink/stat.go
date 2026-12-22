package hardlink

import (
	"io/fs"
	"syscall"
)

// linkCount is the number of hard links of a file, 0 when the system gives none.
func linkCount(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink) //nolint:unconvert // Nlink's type differs by architecture
	}
	return 0
}
