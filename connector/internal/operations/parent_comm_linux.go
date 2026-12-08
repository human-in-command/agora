//go:build linux

package operations

func readParentComm(ppid int) string {
	return readProcComm("/proc", ppid)
}
