//go:build windows

package pi

import "agora/connector/internal/tools/turnspine"

// terminatePid: no orderly signal on Windows (turns there never go through a relay).
func terminatePid(pid int) error { return turnspine.StopPid(pid) }
