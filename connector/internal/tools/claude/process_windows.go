//go:build windows

package claude

// The Claude Code processes the connector starts on Windows.
//
// The connector runs in the "Odea" scheduled task, therefore in its job object:
// `schtasks /End` (installing an update, restart) terminates the whole job,
// descendants included. On Linux, the connector takes its spawns out of its
// control group (machine.OutsideService, systemd-run): the `claude daemon run`
// service, born from the first `claude --bg`, and the background sessions it
// hosts survive its restart. On Windows, the equivalent is
// CREATE_BREAKAWAY_FROM_JOB: the process and its descendants leave the job — if
// the job allows it; otherwise (access denied), the spawn is redone inside the
// job, as before.
//
// The `claude --resume -p` resume turn (until then not ported on Windows: the
// messages of a dead conversation waited forever) starts the same way, without a
// console, in its own group — the spawn of machineWindows.LancerDetache.

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// CreateProcess limits the whole command line to 32,767 UTF-16 characters; the
// wake-up text (last argument, escaped) stays well below — the rest waits for the
// next turn.
func init() { promptMax = 20 * 1024 }

// exitJob: the process will leave the scheduled task's job (outsideJob), or
// stay in it; the console remains that of the connector.
func exitJob(c *exec.Cmd, outsideJob bool) {
	if !outsideJob {
		c.SysProcAttr = nil
		return
	}
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
}

// jobExitRefused: the job forbids leaving it.
func jobExitRefused(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) }

func startDetached(cmd []string, folder string, env []string, output, errs string) (int, error) {
	if len(cmd) == 0 {
		return 0, errors.New("empty command")
	}
	launch := func(outsideJob bool) (*exec.Cmd, error) {
		so, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, err
		}
		defer so.Close()
		se, err := os.OpenFile(errs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, err
		}
		defer se.Close()
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Dir, c.Env, c.Stdout, c.Stderr = folder, env, so, se
		flags := uint32(windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS)
		if outsideJob {
			flags |= windows.CREATE_BREAKAWAY_FROM_JOB
		}
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		return c, c.Start()
	}
	c, err := launch(true)
	if err != nil && jobExitRefused(err) {
		c, err = launch(false)
	}
	if err != nil {
		return 0, err
	}
	go func() { _ = c.Wait() }()
	return c.Process.Pid, nil
}

// isArgListTooLong: CreateProcess hit the command line length limit
// (ERROR_FILENAME_EXCED_RANGE, 206).
func isArgListTooLong(err error) bool { return errors.Is(err, syscall.Errno(206)) }
