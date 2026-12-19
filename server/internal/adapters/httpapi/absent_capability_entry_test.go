package httpapi

import (
	"encoding/json"
	"testing"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func TestAbsentCapabilityEntryCarriesCodeOrFreeText(t *testing.T) {
	t.Parallel()
	byServer := codedAbsentCapabilityEntry(apiv3.CapabilityUnavailable, "session", domain.NoticeSessionEnded)
	if string(byServer.Reason) != "null" || byServer.ReasonCode == nil || *byServer.ReasonCode != "session_ended" {
		t.Fatalf("server decision: %+v, want the code alone", byServer)
	}
	toolDecision := absentCapabilityEntry(string(apiv3.CapabilityUnavailable), "tool_excluded", "installation")
	if string(toolDecision.Reason) != "null" || toolDecision.ReasonCode == nil || *toolDecision.ReasonCode != "tool_excluded" {
		t.Fatalf("tool decision: %+v, want the code alone", toolDecision)
	}
	free := absentCapabilityEntry(string(apiv3.CapabilityUnsupported), "adapter x does not implement y()", "session")
	var text string
	if err := json.Unmarshal(free.Reason, &text); err != nil || text != "adapter x does not implement y()" || free.ReasonCode != nil {
		t.Fatalf("connector text: %+v, want the text alone", free)
	}
	yes := presentCapabilityEntry("session")
	if string(yes.Reason) != "null" || yes.ReasonCode != nil {
		t.Fatalf("present entry: %+v, want null reason and null reason_code", yes)
	}
}
