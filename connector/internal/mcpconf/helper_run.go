package mcpconf

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
)

// RunHelper executes a headersHelper command via `bash -c` with a short
// timeout and bounded stdout. The returned error never includes stdout or
// stderr because they may contain secrets.
func RunHelper(folder, helper string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), HelperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", helper)
	cmd.Dir = folder
	cmd.Stderr = io.Discard
	var output bound
	output.n = MaxHelperOutput
	cmd.Stdout = &output
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errors.New("timeout")
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("exit code %d", ee.ExitCode())
		}
		return nil, errors.New("failed to start")
	}
	if output.excess {
		return nil, errors.New("output too large")
	}
	var raw map[string]any
	if json.Unmarshal(bytes.TrimSpace(output.b.Bytes()), &raw) != nil {
		return nil, errors.New("non-JSON output")
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("output is not a headers object")
		}
		out[k] = s
	}
	return out, nil
}

type bound struct {
	n      int
	b      bytes.Buffer
	excess bool
}

func (w *bound) Write(p []byte) (int, error) {
	n := len(p)
	if w.b.Len() >= w.n {
		w.excess = true
		return n, nil
	}
	if len(p) > w.n-w.b.Len() {
		w.excess = true
		p = p[:w.n-w.b.Len()]
	}
	_, _ = w.b.Write(p)
	return n, nil
}
