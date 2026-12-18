package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
)

// TestProposalJSONWireShape pins the proposal objects and their envelopes on
// the wire: the base proposal, the detail with its block version, staleness,
// decider and diff, and the create, list, decision and withdraw responses.
// The expected strings were produced by the map-based encoder before the
// proposal became a typed struct.
func TestProposalJSONWireShape(t *testing.T) {
	ts := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ts2 := time.Date(2026, 12, 2, 11, 30, 0, 0, time.UTC)
	author := domain.ActorIdentity{AgentID: 1, Name: "agent-a", Machine: "m1", AgentType: "claude"}
	s := func(v string) *string { return &v }
	i := func(v int) *int { return &v }
	open := domain.BlockProposal{ID: 50, BlockID: 30, DeckID: 10, ThreadID: 20, Operation: "edit", Content: s("Hello brave world"), Reason: s("clearer"), VersionBase: 2, State: "open", Author: author, At: ts}
	accepted := domain.BlockProposal{ID: 51, BlockID: 30, DeckID: 10, ThreadID: 20, Operation: "edit", Content: s("Hello"), VersionBase: 2, State: "accepted", Author: author, At: ts, DecidedAt: &ts2, ResultVersion: i(3)}
	rejected := domain.BlockProposal{ID: 52, BlockID: 30, DeckID: 10, ThreadID: 20, Operation: "edit", Content: s("x"), VersionBase: 2, State: "rejected", Author: author, At: ts, DecidedAt: &ts2, DecisionReason: s("no")}
	archive := domain.BlockProposal{ID: 53, BlockID: 30, DeckID: 10, ThreadID: 20, Operation: "archive", VersionBase: 3, State: "open", Author: author, At: ts}
	attach := domain.BlockProposal{ID: 54, BlockID: 31, DeckID: 10, ThreadID: 20, Operation: "edit", Caption: s("New caption"), VersionBase: 1, State: "open", Author: author, At: ts}
	decider := s("louis")
	detail := func(p domain.BlockProposal, blockVersion int, by *string, blockType string, baseContent, baseCaption *string) proposalDetailResponse {
		return proposalDetailToJSON(p, blockVersion, by, proposalDiff(p, blockType, baseContent, baseCaption))
	}
	decided := detail(rejected, 2, decider, "text", nil, nil)

	cases := map[string]any{
		"base_open":           proposalToJSON(open),
		"base_accepted":       proposalToJSON(accepted),
		"base_rejected":       proposalToJSON(rejected),
		"base_archive":        proposalToJSON(archive),
		"detail_open_stale":   detail(open, 3, nil, "text", s("Hello world"), nil),
		"detail_open_fresh":   detail(open, 2, nil, "text", s("Hello world"), nil),
		"detail_accepted":     detail(accepted, 3, decider, "text", s("Hello world"), nil),
		"detail_rejected":     decided,
		"detail_archive":      detail(archive, 3, nil, "text", s("Hello"), nil),
		"detail_attachment":   detail(attach, 1, nil, "attachment", nil, s("Old caption")),
		"create_envelope":     proposalCreateResponse{Proposal: proposalToJSON(open), Woken: []string{"a@m"}},
		"create_envelope_nil": proposalCreateResponse{Proposal: proposalToJSON(open)},
		"list_envelope":       proposalListResponse{Items: []proposalResponse{proposalToJSON(open)}, Total: 1},
		"list_empty":          proposalListResponse{Items: []proposalResponse{}},
		"decision_envelope":   proposalDecisionResponse{Proposal: decided, Woken: []string{}},
		"withdraw_envelope":   proposalWithdrawResponse{Proposal: detail(accepted, 3, nil, "text", nil, nil)},
	}
	want := map[string]string{
		"base_open":           "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"caption\":null,\"content\":\"Hello brave world\",\"decided_at\":null,\"decision_reason\":null,\"document_id\":10,\"id\":50,\"operation\":\"edit\",\"reason\":\"clearer\",\"result_version\":null,\"secret_like\":[],\"state\":\"open\",\"thread_id\":20}",
		"base_accepted":       "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"caption\":null,\"content\":\"Hello\",\"decided_at\":\"2026-12-02T11:30:00Z\",\"decision_reason\":null,\"document_id\":10,\"id\":51,\"operation\":\"edit\",\"reason\":null,\"result_version\":3,\"secret_like\":[],\"state\":\"accepted\",\"thread_id\":20}",
		"base_rejected":       "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"caption\":null,\"content\":\"x\",\"decided_at\":\"2026-12-02T11:30:00Z\",\"decision_reason\":\"no\",\"document_id\":10,\"id\":52,\"operation\":\"edit\",\"reason\":null,\"result_version\":null,\"secret_like\":[],\"state\":\"rejected\",\"thread_id\":20}",
		"base_archive":        "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":3,\"block_id\":30,\"caption\":null,\"content\":null,\"decided_at\":null,\"decision_reason\":null,\"document_id\":10,\"id\":53,\"operation\":\"archive\",\"reason\":null,\"result_version\":null,\"secret_like\":[],\"state\":\"open\",\"thread_id\":20}",
		"detail_open_stale":   "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"block_version\":3,\"caption\":null,\"content\":\"Hello brave world\",\"decided_at\":null,\"decision_reason\":null,\"diff\":\"@@ -1,1 +1,1 @@\\n-Hello world\\n+Hello brave world\\n\",\"document_id\":10,\"id\":50,\"operation\":\"edit\",\"reason\":\"clearer\",\"result_version\":null,\"secret_like\":[],\"stale\":true,\"state\":\"open\",\"thread_id\":20}",
		"detail_open_fresh":   "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"block_version\":2,\"caption\":null,\"content\":\"Hello brave world\",\"decided_at\":null,\"decision_reason\":null,\"diff\":\"@@ -1,1 +1,1 @@\\n-Hello world\\n+Hello brave world\\n\",\"document_id\":10,\"id\":50,\"operation\":\"edit\",\"reason\":\"clearer\",\"result_version\":null,\"secret_like\":[],\"stale\":false,\"state\":\"open\",\"thread_id\":20}",
		"detail_accepted":     "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"block_version\":3,\"caption\":null,\"content\":\"Hello\",\"decided_at\":\"2026-12-02T11:30:00Z\",\"decided_by\":\"louis\",\"decision_reason\":null,\"diff\":\"@@ -1,1 +1,1 @@\\n-Hello world\\n+Hello\\n\",\"document_id\":10,\"id\":51,\"operation\":\"edit\",\"reason\":null,\"result_version\":3,\"secret_like\":[],\"stale\":false,\"state\":\"accepted\",\"thread_id\":20}",
		"detail_rejected":     "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"block_version\":2,\"caption\":null,\"content\":\"x\",\"decided_at\":\"2026-12-02T11:30:00Z\",\"decided_by\":\"louis\",\"decision_reason\":\"no\",\"diff\":\"@@ -1,1 +1,1 @@\\n-\\n+x\\n\",\"document_id\":10,\"id\":52,\"operation\":\"edit\",\"reason\":null,\"result_version\":null,\"secret_like\":[],\"stale\":false,\"state\":\"rejected\",\"thread_id\":20}",
		"detail_archive":      "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":3,\"block_id\":30,\"block_version\":3,\"caption\":null,\"content\":null,\"decided_at\":null,\"decision_reason\":null,\"diff\":null,\"document_id\":10,\"id\":53,\"operation\":\"archive\",\"reason\":null,\"result_version\":null,\"secret_like\":[],\"stale\":false,\"state\":\"open\",\"thread_id\":20}",
		"detail_attachment":   "{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":1,\"block_id\":31,\"block_version\":1,\"caption\":\"New caption\",\"content\":null,\"decided_at\":null,\"decision_reason\":null,\"diff\":\"@@ -1,1 +1,1 @@\\n-Old caption\\n+New caption\\n\",\"document_id\":10,\"id\":54,\"operation\":\"edit\",\"reason\":null,\"result_version\":null,\"secret_like\":[],\"stale\":false,\"state\":\"open\",\"thread_id\":20}",
		"create_envelope":     "{\"proposal\":{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"caption\":null,\"content\":\"Hello brave world\",\"decided_at\":null,\"decision_reason\":null,\"document_id\":10,\"id\":50,\"operation\":\"edit\",\"reason\":\"clearer\",\"result_version\":null,\"secret_like\":[],\"state\":\"open\",\"thread_id\":20},\"woken\":[\"a@m\"]}",
		"create_envelope_nil": "{\"proposal\":{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"caption\":null,\"content\":\"Hello brave world\",\"decided_at\":null,\"decision_reason\":null,\"document_id\":10,\"id\":50,\"operation\":\"edit\",\"reason\":\"clearer\",\"result_version\":null,\"secret_like\":[],\"state\":\"open\",\"thread_id\":20},\"woken\":null}",
		"list_envelope":       "{\"has_more\":false,\"items\":[{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"caption\":null,\"content\":\"Hello brave world\",\"decided_at\":null,\"decision_reason\":null,\"document_id\":10,\"id\":50,\"operation\":\"edit\",\"reason\":\"clearer\",\"result_version\":null,\"secret_like\":[],\"state\":\"open\",\"thread_id\":20}],\"next_cursor\":null,\"total\":1}",
		"list_empty":          "{\"has_more\":false,\"items\":[],\"next_cursor\":null,\"total\":0}",
		"decision_envelope":   "{\"proposal\":{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"block_version\":2,\"caption\":null,\"content\":\"x\",\"decided_at\":\"2026-12-02T11:30:00Z\",\"decided_by\":\"louis\",\"decision_reason\":\"no\",\"diff\":\"@@ -1,1 +1,1 @@\\n-\\n+x\\n\",\"document_id\":10,\"id\":52,\"operation\":\"edit\",\"reason\":null,\"result_version\":null,\"secret_like\":[],\"stale\":false,\"state\":\"rejected\",\"thread_id\":20},\"woken\":[]}",
		"withdraw_envelope":   "{\"proposal\":{\"at\":\"2026-12-01T10:00:00Z\",\"author\":{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"},\"base_version\":2,\"block_id\":30,\"block_version\":3,\"caption\":null,\"content\":\"Hello\",\"decided_at\":\"2026-12-02T11:30:00Z\",\"decision_reason\":null,\"diff\":\"@@ -1,1 +1,1 @@\\n-\\n+Hello\\n\",\"document_id\":10,\"id\":51,\"operation\":\"edit\",\"reason\":null,\"result_version\":3,\"secret_like\":[],\"stale\":false,\"state\":\"accepted\",\"thread_id\":20}}",
	}
	for name, v := range cases {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != want[name] {
			t.Errorf("%s: proposal JSON changed\n got: %s\nwant: %s", name, raw, want[name])
		}
	}
}
