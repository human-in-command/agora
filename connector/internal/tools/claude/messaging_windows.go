//go:build windows

package claude

// Claude Code's messaging on native Windows: a named pipe (`\\.\pipe\…`, hidden
// help of `--messaging-socket-path`: "a Unix domain socket on Mac/Linux, a
// \\.\pipe\ name on Windows", binary 2.1.286). The server is the same line server
// (an authentication line, then the message): we write the same bytes there as on
// the Unix socket. Not tested on a Windows machine: reliability "assumed".
//
// Opened as a client with CreateFile (os.OpenFile), in asynchronous I/O
// (FILE_FLAG_OVERLAPPED) to have timeouts. A pipe has no half-close:
// FlushFileBuffers waits until the server has read everything, then we close,
// without waiting for a response.

import (
	"errors"
	"net"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"agora/connector/internal/contract"
)

const (
	viaMessaging         = `session messaging named pipe (CLAUDE_CODE_MESSAGING_SOCKET, \\.\pipe\…)`
	messagingReliability = contract.Assumed
)

// IsPipe: a local named pipe name.
func IsPipe(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, "/", `\`))
	return strings.HasPrefix(p, `\\.\pipe\`)
}

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procWaitNamedPipe = kernel32.NewProc("WaitNamedPipeW")
)

// pipePresent: a one millisecond WaitNamedPipe, which takes no instance:
// present if an instance is free, or all are busy (ERROR_SEM_TIMEOUT); absent
// (ERROR_FILE_NOT_FOUND) otherwise.
func pipePresent(p string) (bool, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return false, err
	}
	if err := procWaitNamedPipe.Find(); err != nil {
		return false, err
	}
	r, _, e := procWaitNamedPipe.Call(uintptr(unsafe.Pointer(name)), 1)
	if r != 0 || errors.Is(e, windows.ERROR_SEM_TIMEOUT) {
		return true, nil
	}
	return false, e
}

// isChannel: a present pipe, or an AF_UNIX socket.
func isChannel(p string) (bool, error) {
	if IsPipe(p) {
		return pipePresent(p)
	}
	return isSocket(p)
}

func openChannel(path string) (channel, error) {
	if !IsPipe(path) {
		return net.DialTimeout("unix", path, 5*time.Second)
	}
	end := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(path, os.O_RDWR|windows.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) || time.Now().After(end) {
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// endWrite: Unix socket: half-close and read of the response; pipe:
// FlushFileBuffers (5 s at most), no read.
func endWrite(c channel) bool {
	if u, ok := c.(*net.UnixConn); ok {
		_ = u.CloseWrite()
		return true
	}
	if f, ok := c.(*os.File); ok {
		done := make(chan struct{})
		go func() { _ = windows.FlushFileBuffers(windows.Handle(f.Fd())); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	return false
}
