package zcode

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// missingService: an always unavailable contract.ShimService (moved from
// `cmd/agora`: the ZCode hook shim now receives the service as a parameter instead
// of talking to the socket itself).
type missingService struct{}

func (missingService) Send(string, contract.Signal, time.Duration, bool) map[string]any { return nil }
func (missingService) Unsubscribed(string) bool                                         { return false }
func (missingService) Log(string)                                                       {}

// without an answer from the connector, the hook shim falls back to the local list
// of repositories, and says so on its standard error.
func TestRepoAllowedFallback(t *testing.T) {
	env := map[string]string{"AGORA_ZCODE_REPOS": "depot-a"}
	var e bytes.Buffer
	if !repoAllowed("depot-a", "/d", 0, env, missingService{}, &e) || !strings.Contains(e.String(), "falling back to local project list") {
		t.Errorf("fallback: %q", e.String())
	}
	e.Reset()
	if repoAllowed("depot-b", "/d", 0, env, missingService{}, &e) {
		t.Error("depot-b hors de la liste de repli")
	}
}
