//go:build !linux

package operations

func readParentComm(int) string {
	return ""
}
