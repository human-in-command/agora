//go:build !windows

package claude

import (
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A launch failure that wraps E2BIG is named ArgumentListTooLong, never a bare
// OSError.
func TestLaunchArgumentListTooLongNamed(t *testing.T) {
	c, _, d := oversizedLaunchBench(t)
	c.runCmd = func([]string, string, []string, time.Duration) (int, string, string, error) {
		return 0, "", "", errors.Join(syscall.E2BIG)
	}
	_, err := c.Launch(d)
	if err == nil || !strings.Contains(err.Error(), "ArgumentListTooLong") {
		t.Fatalf("ArgumentListTooLong expected, got %v", err)
	}
	if ErrorName(errors.Join(syscall.E2BIG)) != "ArgumentListTooLong" {
		t.Fatal("ErrorName must map E2BIG to ArgumentListTooLong")
	}
	if ErrorName(errors.Join(syscall.E2BIG)) == "OSError" {
		t.Fatal("E2BIG must never surface as a bare OSError")
	}
}
