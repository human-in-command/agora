package machine

// What the folder browser (`agora/host.fs.browse`) has in common between
// Linux (ListDir) and Windows (ListWindowsDir): the condition of
// the capability, and the name of a read error.

import (
	"os"
	"strings"

	"agora/connector/internal/contract"
)

// browseCondition follows `condition_parcourir`.
func browseCondition(r *contract.Rules) string {
	if r == nil {
		return "browsing disabled on this machine (\"discovery\": false in configuration)"
	}
	if len(r.Roots) == 0 {
		if len(r.ToConfirm) > 0 {
			return "no confirmed root: must be confirmed by the owner in Agora's Machines view (" +
				strings.Join(r.ToConfirm, ", ") + ")"
		}
		if len(r.Excluded) > 0 {
			return "this machine's roots are excluded by the owner (Agora Machines view)"
		}
		return "no allowed root on this machine (configured roots do not exist)"
	}
	return ""
}

// errorName: the `type(e).__name__` of a file error.
func errorName(err error) string {
	switch {
	case os.IsNotExist(err):
		return "FileNotFoundError"
	case os.IsPermission(err):
		return "PermissionError"
	}
	return "OSError"
}
