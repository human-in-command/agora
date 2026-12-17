package pi

// The one-shot RPC query: the model catalog is read from Pi itself, with the
// command `get_available_models` on a session-less RPC process (the same
// registry `--list-models` prints as a table):
//
//	echo '{"id":"odea-q","type":"get_available_models"}' | pi --mode rpc --no-session --no-approve
//
// The response record is read on stdout, then stdin is closed (orderly
// shutdown). Only this one command is used; the turns themselves are
// `--mode json` processes (one per turn).

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"time"
)

// queryAvailableModels: runs the one-shot `get_available_models` query
// against `bin`. Returns the models Pi lists (all providers).
func queryAvailableModels(bin string, env []string) ([]verboseModel, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--mode", "rpc", "--no-session", "--no-approve")
	cmd.Env = env
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = nil // diagnostics dropped: stdout is the protocol
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		_, _ = stdin.Write([]byte(`{"id":"odea-q","type":"get_available_models"}` + "\n"))
		_ = stdin.Close()
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	var models []verboseModel
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if !strings.Contains(line, `"odea-q"`) {
			continue
		}
		m, err := ParseModelsRecord([]byte(line))
		if err != nil {
			_ = cmd.Wait()
			return nil, err
		}
		models = m
		break
	}
	_ = cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, ctx.Err()
	}
	if models == nil {
		return nil, nil
	}
	return models, nil
}
