package gemini

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agora/connector/internal/state"
)

// -- real start (detached relay on Linux, otherwise direct pipes) -------------------------

func shortACPHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

func (a *Agent) acpEnginePaths(key string) (socket, errs, journal string, err error) {
	d := a.acpEnginesFolder()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", "", "", err
	}
	base := filepath.Join(d, shortACPHash(key))
	return base + ".sock", base + ".err", base + ".relais.log", nil
}

func (a *Agent) acpEnginesFolder() string {
	if a.enginesFolder != "" {
		return a.enginesFolder
	}
	return filepath.Join(state.For(a.home, runtime.GOOS).State, "gemini-moteurs")
}

// startRealACP: starts an `agy acp` server — through a detached relay outside
// the service's cgroup on Linux when possible (it survives restarts of the
// connector), otherwise through direct pipes in its own process group.
func (a *Agent) startRealACP(cfg acpConfig) (acpEngine, *persistedACPRelay, error) {
	argv, err := ACPCommand(cfg.Binary, cfg.Args)
	if err != nil {
		return nil, nil, err
	}
	if m, rel, errR := a.startRelayACP(cfg, argv); errR == nil {
		return m, rel, nil
	}
	m, err := startDirectACP(cfg, argv)
	return m, nil, err
}

func (a *Agent) startRelayACP(cfg acpConfig, engineArgv []string) (acpEngine, *persistedACPRelay, error) {
	if a.goos != "linux" || a.offService == nil || a.machine == nil {
		return nil, nil, errors.New("acp relay unavailable")
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return nil, nil, errors.New("executable not found")
	}
	socket, errs, relayJournal, err := a.acpEnginePaths(cfg.Key)
	if err != nil {
		return nil, nil, err
	}
	_ = os.Remove(socket)
	relayArgv := []string{self, "__relais-gemini", "--socket", socket, "--erreurs", errs,
		"--journal", relayJournal, "--"}
	relayArgv = append(relayArgv, engineArgv...)
	unit := fmt.Sprintf("odea-gemini-acp-%s-%d", shortACPHash(cfg.Key), time.Now().UnixNano())
	cmdArgv := a.offService(relayArgv, unit)
	if len(cmdArgv) == 0 || cmdArgv[0] == relayArgv[0] {
		return nil, nil, errors.New("systemd scope unavailable")
	}
	cmd := exec.Command(cmdArgv[0], cmdArgv[1:]...)
	cmd.Dir, cmd.Env = cfg.Folder, cfg.Env
	prepareTree(cmd)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	go func() { _ = cmd.Wait() }()

	end := time.Now().Add(acpSocketTimeout)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(end) {
			_ = stopPid(cmd.Process.Pid)
			return nil, nil, errors.New("gemini relay socket did not appear")
		}
		time.Sleep(acpSocketStep)
	}
	var banner acpRelayBanner
	var cli *acpClient
	cli, banner, err = a.plugACPSocket(cfg, socket, errs)
	if err != nil {
		_ = stopPid(cmd.Process.Pid)
		return nil, nil, err
	}
	rel := &persistedACPRelay{
		SystemdUnit: unit,
		Socket:      socket,
		Errors:      errs,
		PID:         banner.PID,
		Start:       banner.Start,
		EnginePID:   banner.Engine.PID,
		EngineStart: banner.Engine.Start,
	}
	cli.shut = func() { a.cutACPRelay(rel) }
	return cli, rel, nil
}

func (a *Agent) plugACPSocket(cfg acpConfig, socket, errs string) (*acpClient, acpRelayBanner, error) {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil, acpRelayBanner{}, err
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, acpRelayBanner{}, err
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		_ = conn.Close()
		return nil, acpRelayBanner{}, fmt.Errorf("missing relay banner: %w", err)
	}
	var b acpRelayBanner
	if json.Unmarshal(line, &b) != nil || b.Relay != 1 {
		_ = conn.Close()
		return nil, acpRelayBanner{}, fmt.Errorf("unreadable relay banner")
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, acpRelayBanner{}, err
	}
	cli := newACPClientFromStream(reader, conn, cfg, true, errs, nil, true)
	return cli, b, nil
}

func (a *Agent) cutACPRelay(rel *persistedACPRelay) {
	if rel == nil {
		return
	}
	if rel.PID > 0 && (rel.Start == "" || a.alive(rel.PID, rel.Start)) {
		stopRelayProcess(rel.PID, func() bool {
			return rel.Start != "" && a.alive(rel.PID, rel.Start)
		})
	}
	if rel.EnginePID > 0 && (rel.EngineStart == "" || a.alive(rel.EnginePID, rel.EngineStart)) {
		_ = stopPid(rel.EnginePID)
	}
	if rel.Socket != "" {
		_ = os.Remove(rel.Socket)
	}
	if rel.Errors != "" {
		_ = os.Remove(rel.Errors)
		_ = os.Remove(strings.TrimSuffix(rel.Errors, ".err") + ".relais.log")
	}
}

func startDirectACP(cfg acpConfig, argv []string) (acpEngine, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = cfg.Folder, cfg.Env
	prepareTree(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	procFinished := make(chan struct{})
	reader := bufio.NewReader(stdout)
	cli := newACPClientFromStream(reader, stdin, cfg, false, "", nil, false)
	if cmd.Process != nil {
		cli.enginePID = cmd.Process.Pid
	}
	cli.shut = func() {
		_ = stopTree(cmd, procFinished)
	}
	errEnd := make(chan struct{})
	go func() {
		cli.keepError(stderr)
		close(errEnd)
	}()
	cli.launchReading(reader, func() {
		<-errEnd
		_ = cmd.Wait()
		close(procFinished)
		if cmd.Process != nil {
			_ = stopPid(cmd.Process.Pid)
		}
	})
	return cli, nil
}
