//go:build windows

package main

// The takeover on Windows (decision: update.DecideHandover).
//
// The only process ever terminated: the holder of the connecteur.lock lock,
// identified by the pid it wrote in it, opened ONCE (the handle pins the
// process: the checks and the stop target the same object, a reused pid
// cannot slip in between), whose executable is an agora from ~/.agora/bin,
// and of a version older than this one. The lock is checked again to be
// held, by the same pid, right before TerminateProcess. Nothing else:
// neither its children, nor a process outside ~/.agora/bin.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/shim"
	"agora/connector/internal/state"
	"agora/connector/internal/update"
	"agora/connector/internal/version"
)

// shutdownDoneWait: after TerminateProcess, the wait for its end.
const shutdownDoneWait = 10 * time.Second

// takeOver: the lock `chemin` is held. Until update.LockRetakeTimeout,
// retry to take it; if its holder is an older connector, stop it (at its
// request, otherwise terminated); if it exits on its own or no longer
// exists, take the lock back. Returns the lock taken, otherwise logs the
// refusal and returns nil. `service`: started as a service (not
// `--une-fois`).
func takeOver(m contract.Machine, path string, ch state.Paths, service bool, log func(string)) contract.Lock {
	if exe, err := os.Executable(); !service || err != nil || !strings.EqualFold(filepath.Dir(exe), ch.Bin) {
		raw, _ := os.ReadFile(path)
		vs, answers, _ := socketState(m, 3*time.Second, "")
		log(refusedLockLine(path, update.ReadLockPID(raw), vs, answers, "pas de prise de relais hors du service installé dans "+ch.Bin))
		return nil
	}
	g := &windowsOperations{m: m, path: path, bin: ch.Bin, log: log}
	defer g.shut()
	r := update.HandOver(version.Version, g, update.Read(ch.Update))
	if r.Taken {
		return g.lock
	}
	log(refusedLockLine(path, r.Holder.PID, r.Holder.SocketVersion, g.answers,
		fmt.Sprintf("%s ; verrou toujours tenu après %d s", r.Decision.Reason, int(update.LockRetakeTimeout.Seconds()))))
	return nil
}

// windowsOperations: update.HandoverActions on this machine. The holder's handle is
// opened ONCE per pid (it pins the process: checks and stop target the same
// object, a reused pid cannot slip in between).
type windowsOperations struct {
	m       contract.Machine
	path    string
	bin     string
	log     func(string)
	lock    contract.Lock
	pid     int
	h       windows.Handle
	answers bool // the socket answered at the last Observe
}

func (g *windowsOperations) TakeLock() bool {
	if v, err := g.m.Lock(g.path); err == nil && v != nil {
		g.lock = v
		return true
	}
	return false
}

func (g *windowsOperations) Observed() update.Holder {
	raw, _ := os.ReadFile(g.path)
	pid := update.ReadLockPID(raw)
	if pid != g.pid {
		g.shut()
		g.pid = pid
		if pid > 0 {
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid)); err == nil {
				g.h = h
			} else if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
				g.h = 0 // this pid does not exist
			}
		}
	}
	vs, answers, shutdown := socketState(g.m, 2*time.Second, stopSignal)
	g.answers = answers
	det := update.Holder{PID: pid, Self: os.Getpid(), SocketVersion: vs, ShutdownSignal: shutdown}
	if pid > 0 && g.h == 0 {
		det.Missing = !processExists(pid)
	}
	if g.h != 0 {
		det.ImageInBin = update.AgoraImage(processImage(g.h), g.bin)
		det.Created = processCreation(g.h)
		var code uint32
		det.Missing = windows.GetExitCodeProcess(g.h, &code) == nil && code != 259 // STILL_ACTIVE
	}
	return det
}

func (g *windowsOperations) RequestShutdown() {
	shim.SendSignal(g.m, stopSignal, stopPayload(version.Version), 5*time.Second, false)
}

// Finish: TerminateProcess on the handle opened by Observe, after
// checking again that the lock is still held, by this pid.
func (g *windowsOperations) Finish(pid int) error {
	if pid != g.pid || g.h == 0 {
		return fmt.Errorf("processus %d inaccessible : jamais arrêté à l'aveugle", pid)
	}
	if !machine.LockHeld(g.path) {
		return nil // released on its own: the next try takes it
	}
	if raw, _ := os.ReadFile(g.path); update.ReadLockPID(raw) != pid {
		return fmt.Errorf("le détenteur du verrou a changé pendant la vérification : rien arrêté")
	}
	var code uint32
	if windows.GetExitCodeProcess(g.h, &code) != nil || code != 259 { // STILL_ACTIVE
		return nil
	}
	if err := windows.TerminateProcess(g.h, 1); err != nil {
		return err
	}
	_, _ = windows.WaitForSingleObject(g.h, uint32(shutdownDoneWait/time.Millisecond))
	g.log(fmt.Sprintf("relais : pid %d (%s) terminé", pid, processImage(g.h)))
	return nil
}

func (g *windowsOperations) Now() time.Time        { return time.Now() }
func (g *windowsOperations) Sleep(d time.Duration) { time.Sleep(d) }
func (g *windowsOperations) Journal(l string)      { g.log(l) }

func (g *windowsOperations) shut() {
	if g.h != 0 {
		windows.CloseHandle(g.h)
		g.h = 0
	}
}

// processExists: false only if Windows says this pid does not exist
// (access denied: it exists).
func processExists(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err == nil {
		windows.CloseHandle(h)
		return true
	}
	return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
}

// processImage: the path of the process's executable ("": unreadable).
func processImage(h windows.Handle) string {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// processCreation: the creation time of the process (zero: unreadable).
func processCreation(h windows.Handle) time.Time {
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return time.Time{}
	}
	return time.Unix(0, c.Nanoseconds()).UTC()
}

// stopBeforeRestart: `agora update` on Windows, before restarting the task:
// the connector in place, if it is older than `fresh` and knows how to stop
// on request, is stopped through its socket (it can live outside the task,
// which schtasks /End does not reach). Otherwise the new instance will take
// over at startup (takeOver).
func stopBeforeRestart(m contract.Machine, fresh string, say func(string)) {
	vs, answers, shutdown := socketState(m, 3*time.Second, stopSignal)
	send, line := shutdownBeforeRestartDecision(vs, answers, shutdown, fresh)
	if line != "" {
		say(line)
	}
	if !send {
		return
	}
	who := vs
	if who == "" {
		who = "in place"
	}
	shim.SendSignal(m, stopSignal, stopPayload(fresh), 5*time.Second, false)
	end := time.Now().Add(update.WaitShutdownRequested)
	for time.Now().Before(end) {
		if _, r, _ := socketState(m, time.Second, ""); !r {
			say(fmt.Sprintf("connector %s stopped on request", who))
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	say(fmt.Sprintf("connector %s still there after the stop request; the new version will take over at startup", who))
}
