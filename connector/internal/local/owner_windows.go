//go:build windows

package local

import "os"

// ownerOf: no uid on Windows (the folder's ACL protects); stands for
// the current user.
func ownerOf(os.FileInfo) int { return os.Getuid() }
