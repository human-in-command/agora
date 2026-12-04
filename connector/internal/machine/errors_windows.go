// Moved from internal/local/erreurs_win.go: a capability of the machine
// (SystemErrorName) rather than a direct call guarded by `Name() ==
// "windows"`.
package machine

// WindowsErrorName: the `type(e).__name__` Python would raise on Windows for
// this Win32 or Winsock error code; "" if no particular name (OSError).
// Pure: tested on Linux.
func WindowsErrorName(code uintptr) string {
	switch code {
	case 10061: // WSAECONNREFUSED
		return "ConnectionRefusedError"
	case 2, 3: // ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND
		return "FileNotFoundError"
	case 5, 10013: // ERROR_ACCESS_DENIED, WSAEACCES
		return "PermissionError"
	case 10054: // WSAECONNRESET
		return "ConnectionResetError"
	case 10053: // WSAECONNABORTED
		return "ConnectionAbortedError"
	case 109, 232: // ERROR_BROKEN_PIPE, ERROR_NO_DATA (pipe being closed)
		return "BrokenPipeError"
	case 10060, 121: // WSAETIMEDOUT, ERROR_SEM_TIMEOUT
		return "TimeoutError"
	}
	return ""
}
