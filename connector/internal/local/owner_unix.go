//go:build unix

package local

import (
	"os"
	"syscall"
)

// ownerOf: the uid of a file's owner.
func ownerOf(st os.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Uid)
	}
	return -1
}
