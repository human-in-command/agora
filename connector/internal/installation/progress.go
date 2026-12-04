package installation

import (
	"fmt"
	"io"
	"sync"
)

// Step: a step of the application of the choices, as the page and the
// terminal follow it.
type Step struct {
	Name   string `json:"nom"`
	State  string `json:"etat"` // en_cours, fait, echec, saute
	Detail string `json:"detail,omitempty"`
}

// Progress: the steps, the summary and the end. Safe across goroutines;
// each change is also written on `Output` (the terminal), if set.
type Progress struct {
	mu     sync.Mutex
	steps  []Step
	report []string
	done   bool
	code   int
	Output io.Writer
}

// View: a copy, for the page.
type ProgressView struct {
	Steps    []Step   `json:"etapes"`
	Report   []string `json:"bilan"`
	Finished bool     `json:"fini"`
	Code     int      `json:"code"`
}

func (a *Progress) View() ProgressView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ProgressView{Steps: append([]Step{}, a.steps...), Report: append([]string{}, a.report...), Finished: a.done, Code: a.code}
}

func (a *Progress) write(format string, args ...any) {
	if a.Output != nil {
		fmt.Fprintf(a.Output, format+"\n", args...)
	}
}

// Start: a step starts.
func (a *Progress) Start(name string) {
	a.mu.Lock()
	a.steps = append(a.steps, Step{Name: name, State: "en_cours"})
	a.mu.Unlock()
	a.write("… %s", name)
}

func (a *Progress) finish(currentState, detail string) {
	a.mu.Lock()
	if n := len(a.steps); n > 0 {
		a.steps[n-1].State, a.steps[n-1].Detail = currentState, detail
	}
	a.mu.Unlock()
}

// Row: a detail line under the current step (accumulated).
func (a *Progress) Row(l string) {
	if l == "" {
		return
	}
	a.mu.Lock()
	if n := len(a.steps); n > 0 {
		if a.steps[n-1].Detail != "" {
			a.steps[n-1].Detail += "\n"
		}
		a.steps[n-1].Detail += l
	}
	a.mu.Unlock()
	a.write("    %s", l)
}

// Succeed, Fail, Skip: the end of the current step.
func (a *Progress) Succeed() {
	a.mu.Lock()
	if n := len(a.steps); n > 0 {
		a.steps[n-1].State = "fait"
	}
	a.mu.Unlock()
}

func (a *Progress) Fail(err error) {
	a.mu.Lock()
	if n := len(a.steps); n > 0 {
		a.steps[n-1].State = "echec"
		if a.steps[n-1].Detail != "" {
			a.steps[n-1].Detail += "\n"
		}
		a.steps[n-1].Detail += err.Error()
	}
	a.mu.Unlock()
	a.write("    FAIL: %v", err)
}

func (a *Progress) Skip(why string) {
	a.finish("saute", why)
	a.write("    (skipped: %s)", why)
}

// Report: a line of the final summary.
func (a *Progress) Report(l string) {
	a.mu.Lock()
	a.report = append(a.report, l)
	a.mu.Unlock()
	a.write("  %s", l)
}

// Finish: the end, with the exit code.
func (a *Progress) Finish(code int) {
	a.mu.Lock()
	a.done, a.code = true, code
	a.mu.Unlock()
}

// Finished: is the application finished?
func (a *Progress) Finished() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.done }
