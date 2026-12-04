//go:build windows

package update

// On Windows, a running executable can be RENAMED but neither deleted nor
// replaced: `rename` onto a running target fails. Before renaming onto
// `chemin`, we set it aside: deleted if it is free, otherwise renamed next
// to it (`<chemin>.ancien-<n>`), deleted in a later pass once nothing holds
// it any more.

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Release: `chemin` no longer exists (deleted or set aside); nil if it did
// not exist.
func Release(path string) error {
	oldOnes, _ := filepath.Glob(path + ".ancien-*")
	for _, a := range oldOnes {
		_ = os.Remove(a) // those that nothing holds any more
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	}
	if err := os.Remove(path); err == nil {
		return nil
	}
	return os.Rename(path, path+".ancien-"+strconv.FormatInt(time.Now().UnixNano(), 36))
}
