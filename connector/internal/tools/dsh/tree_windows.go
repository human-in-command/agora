//go:build windows

package dsh

// The CLI is an npm batch launcher (`dsh.cmd`): it must never go through
// cmd.exe (the command line of a .cmd is re-parsed), so the turn's arguments
// travel in environment variables and the call goes through the `.ps1` npm
// ships beside the `.cmd` (the pi pattern). The process-tree kill lives in
// the shared spine (tools/turnspine).

import (
	"fmt"
	"path/filepath"
	"strings"
)

// wrapCommand: on Windows, a `.cmd` bin is called through powershell with
// the arguments in ODEA_DSH_A<n> environment variables.
func wrapCommand(argv []string, env *[]string) []string {
	if len(argv) == 0 {
		return argv
	}
	bin := argv[0]
	ext := strings.ToLower(filepath.Ext(bin))
	if ext != ".cmd" && ext != ".bat" {
		return argv
	}
	ps1 := bin[:len(bin)-len(ext)] + ".ps1"
	call := []string{"&", "$env:ODEA_DSH_PS1"}
	for n, a := range argv[1:] {
		k := fmt.Sprintf("ODEA_DSH_A%d", n)
		*env = append(*env, k+"="+a)
		call = append(call, "$env:"+k)
	}
	*env = append(*env, "ODEA_DSH_PS1="+ps1)
	return []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", strings.Join(call, " ") + "; exit $LASTEXITCODE"}
}
