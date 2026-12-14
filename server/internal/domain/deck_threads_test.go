package domain

import (
	"errors"
	"strings"
	"testing"

	"agora/shared/apiv3"
)

func int64Ptr(v int64) *int64 { return &v }

func TestNormalizeAndEffectiveDeckAccessMode(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		fail bool
	}{
		{"", DeckAccessModeEdit, false},
		{"edit", DeckAccessModeEdit, false},
		{"read", DeckAccessModeRead, false},
		{"readonly", DeckAccessModeRead, false},
		{"READ_ONLY", DeckAccessModeRead, false},
		{"admin", "", true},
	} {
		got, ref := NormalizeDeckAccessMode(tc.raw)
		if tc.fail {
			if ref == nil {
				t.Errorf("NormalizeDeckAccessMode(%q): expected refusal", tc.raw)
			}
			continue
		}
		if ref != nil || got != tc.want {
			t.Errorf("NormalizeDeckAccessMode(%q) = (%q, %v), want (%q, nil)", tc.raw, got, ref, tc.want)
		}
	}

	if got := EffectiveDeckAccessMode(true, DeckAccessModeRead, true); got != DeckAccessModeEdit {
		t.Fatalf("origin must stay edit, got %q", got)
	}
	if got := EffectiveDeckAccessMode(false, DeckAccessModeEdit, false); got != DeckAccessModeEdit {
		t.Fatalf("attached edit without gateway = %q, want edit", got)
	}
	if got := EffectiveDeckAccessMode(false, DeckAccessModeRead, false); got != DeckAccessModeRead {
		t.Fatalf("attached readonly = %q, want read", got)
	}
	if got := EffectiveDeckAccessMode(false, DeckAccessModeEdit, true); got != DeckAccessModeRead {
		t.Fatalf("attached from gateway origin must be read, got %q", got)
	}
}

func TestCanAttachDeck_OriginGovernsAndGuestOneWayValve(t *testing.T) {
	ownerID := int64(10)
	otherOwnerID := int64(20)
	teamID := int64(30)
	otherTeamID := int64(31)

	humanActor := Actor{Kind: ActorOperator, UserID: ownerID, UserLogin: "owner"}
	agentActor := Actor{Kind: ActorSession, UserID: ownerID, AgentID: 100, SessionID: 1000}
	guestActor := Actor{Kind: ActorGateway, GatewayID: 5, GatewayThreadID: 1}

	freeOrigin := ThreadDeckPolicy{ID: 1, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID), CreatedBy: 99}
	closedOrigin := ThreadDeckPolicy{ID: 2, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessInvitation, OwnerUserID: int64Ptr(ownerID), CreatedBy: 99}
	guestOrigin := ThreadDeckPolicy{ID: 3, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID), CreatedBy: 99, HasActiveGateway: true}
	internalTarget := ThreadDeckPolicy{ID: 10, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID), CreatedBy: 100}
	guestTarget := ThreadDeckPolicy{ID: 11, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID), CreatedBy: 100, HasActiveGateway: true}
	otherOwnerTarget := ThreadDeckPolicy{ID: 12, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(otherOwnerID), CreatedBy: 200}
	teamOrigin := ThreadDeckPolicy{ID: 20, State: ThreadStateOpen, Scope: ThreadScopeTeam, TeamVisibility: "team", TeamID: int64Ptr(teamID), CreatedBy: 99}
	teamClosedOrigin := ThreadDeckPolicy{ID: 21, State: ThreadStateOpen, Scope: ThreadScopeTeam, TeamVisibility: "participants", TeamID: int64Ptr(teamID), CreatedBy: 99}
	teamTarget := ThreadDeckPolicy{ID: 22, State: ThreadStateOpen, Scope: ThreadScopeTeam, TeamVisibility: "team", TeamID: int64Ptr(teamID), CreatedBy: 100}
	otherTeamTarget := ThreadDeckPolicy{ID: 23, State: ThreadStateOpen, Scope: ThreadScopeTeam, TeamVisibility: "team", TeamID: int64Ptr(otherTeamID), CreatedBy: 200}

	cases := []struct {
		name       string
		in         AttachDeckInput
		wantStatus int
		wantCode   apiv3.RefusalCode
	}{
		{
			name: "free origin participant attaches to internal thread",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: freeOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true,
			},
		},
		{
			name: "free origin transitive re-share from attached thread B to C",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: freeOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: false, ActorInAnyAttached: true, ActorInTarget: true,
			},
		},
		{
			name: "free origin non-participant of origin or attached threads refused",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: freeOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: false, ActorInAnyAttached: false, ActorInTarget: true,
			},
			wantStatus: 403, wantCode: apiv3.CodeNotParticipant,
		},
		{
			name: "closed origin creator attaches",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: closedOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
			},
		},
		{
			name: "closed origin human attaches",
			in: AttachDeckInput{
				Actor: humanActor, OriginThread: closedOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
			},
		},
		{
			name: "closed origin non-creator participant refused",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: closedOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: false,
			},
			wantStatus: 403, wantCode: apiv3.CodeClosedOriginAttachForbidden,
		},
		{
			name: "closed origin re-sharing from attached thread refused",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: closedOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInAnyAttached: true, ActorInTarget: true, ActorIsOriginCreator: false,
			},
			wantStatus: 403, wantCode: apiv3.CodeClosedOriginAttachForbidden,
		},
		{
			name: "outbound from thread with active guest to internal thread allowed for internal agent",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: guestOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true,
			},
		},
		{
			name: "guest actor can never attach",
			in: AttachDeckInput{
				Actor: guestActor, OriginThread: guestOrigin, TargetThread: internalTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true,
			},
			wantStatus: 403, wantCode: apiv3.CodeAccessDenied,
		},
		{
			name: "inbound to thread with active guest refused for agent",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: freeOrigin, TargetThread: guestTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
			},
			wantStatus: 403, wantCode: apiv3.CodeGuestThreadHumanOnly,
		},
		{
			name: "inbound to thread with active guest allowed for human owner",
			in: AttachDeckInput{
				Actor: humanActor, OriginThread: freeOrigin, TargetThread: guestTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
			},
		},
		{
			name: "out-of-scope target returns 404",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: freeOrigin, TargetThread: otherOwnerTarget,
				ActorInOriginScope: true, ActorInTargetScope: false,
			},
			wantStatus: 404, wantCode: apiv3.CodeNotFound,
		},
		{
			name: "out-of-scope origin returns 404",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: freeOrigin, TargetThread: internalTarget,
				ActorInOriginScope: false, ActorInTargetScope: true,
			},
			wantStatus: 404, wantCode: apiv3.CodeNotFound,
		},
		{
			name: "personal to team refused",
			in: AttachDeckInput{
				Actor: humanActor, OriginThread: freeOrigin, TargetThread: teamTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
			},
			wantStatus: 403, wantCode: apiv3.CodeOutOfScope,
		},
		{
			name: "same team free origin allowed",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: teamOrigin, TargetThread: teamTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true,
			},
		},
		{
			name: "same team participants-only origin non-creator refused",
			in: AttachDeckInput{
				Actor: agentActor, OriginThread: teamClosedOrigin, TargetThread: teamTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
				ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: false,
			},
			wantStatus: 403, wantCode: apiv3.CodeClosedOriginAttachForbidden,
		},
		{
			name: "cross-team returns 404",
			in: AttachDeckInput{
				Actor: humanActor, OriginThread: teamOrigin, TargetThread: otherTeamTarget,
				ActorInOriginScope: true, ActorInTargetScope: true,
			},
			wantStatus: 404, wantCode: apiv3.CodeNotFound,
		},
		{
			name: "archived deck returns 409",
			in: AttachDeckInput{
				Actor: humanActor, OriginThread: freeOrigin, TargetThread: internalTarget,
				DeckArchived: true, ActorInOriginScope: true, ActorInTargetScope: true,
			},
			wantStatus: 409, wantCode: apiv3.CodeDocumentArchived,
		},
		{
			name: "attach to origin itself returns 409",
			in: AttachDeckInput{
				Actor: humanActor, OriginThread: freeOrigin, TargetThread: freeOrigin,
				ActorInOriginScope: true, ActorInTargetScope: true,
			},
			wantStatus: 409, wantCode: apiv3.CodeAlreadyOrigin,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := CanAttachDeck(tc.in)
			if tc.wantStatus == 0 {
				if ref != nil {
					t.Fatalf("expected nil refusal, got %d %s (%s)", ref.Status, ref.Code, ref.Why)
				}
				return
			}
			if ref == nil {
				t.Fatalf("expected refusal %d/%s, got nil", tc.wantStatus, tc.wantCode)
			}
			if ref.Status != tc.wantStatus || ref.Code != tc.wantCode {
				t.Fatalf("got %d/%s, want %d/%s (%s)", ref.Status, ref.Code, tc.wantStatus, tc.wantCode, ref.Why)
			}
		})
	}
}

func TestCanDetachDeck(t *testing.T) {
	ownerID := int64(10)
	human := Actor{Kind: ActorOperator, UserID: ownerID}
	agent := Actor{Kind: ActorSession, UserID: ownerID, AgentID: 100, SessionID: 1000}
	guest := Actor{Kind: ActorGateway, GatewayID: 1, GatewayThreadID: 1}

	freeOrigin := ThreadDeckPolicy{ID: 1, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID)}
	closedOrigin := ThreadDeckPolicy{ID: 2, Scope: ThreadScopePersonal, Access: ThreadAccessInvitation, OwnerUserID: int64Ptr(ownerID)}
	attached := ThreadDeckPolicy{ID: 10, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID)}

	if ref := CanDetachDeck(DetachDeckInput{
		Actor: human, OriginThread: freeOrigin, TargetThread: freeOrigin,
		TargetIsOrigin: true, ActorInOriginScope: true, ActorInTargetScope: true,
	}); ref == nil || ref.Status != 409 || ref.Code != apiv3.CodeCannotDetachOrigin {
		t.Fatalf("detaching origin must fail 409 cannot_detach_origin, got %v", ref)
	}
	if ref := CanDetachDeck(DetachDeckInput{
		Actor: guest, OriginThread: freeOrigin, TargetThread: attached,
		ActorInOriginScope: true, ActorInTargetScope: true,
	}); ref == nil || ref.Status != 403 {
		t.Fatalf("guest detach must fail 403, got %v", ref)
	}
	// Attached thread can detach itself.
	if ref := CanDetachDeck(DetachDeckInput{
		Actor: agent, OriginThread: closedOrigin, TargetThread: attached,
		ActorInOriginScope: true, ActorInTargetScope: true, ActorInTarget: true,
	}); ref != nil {
		t.Fatalf("attached thread participant should detach itself, got %v", ref)
	}
	// Origin thread (free) participant can revoke attached thread.
	if ref := CanDetachDeck(DetachDeckInput{
		Actor: agent, OriginThread: freeOrigin, TargetThread: attached,
		ActorInOriginScope: true, ActorInTargetScope: true, ActorInOrigin: true,
	}); ref != nil {
		t.Fatalf("free origin participant should revoke attached thread, got %v", ref)
	}
	// Origin thread (closed) non-creator cannot revoke another attached thread.
	if ref := CanDetachDeck(DetachDeckInput{
		Actor: agent, OriginThread: closedOrigin, TargetThread: attached,
		ActorInOriginScope: true, ActorInTargetScope: true, ActorInOrigin: true, ActorIsOriginCreator: false,
	}); ref == nil || ref.Status != 403 {
		t.Fatalf("closed origin non-creator must be refused revoking attached thread, got %v", ref)
	}
	// Unrelated sibling attached thread cannot detach another attached thread.
	if ref := CanDetachDeck(DetachDeckInput{
		Actor: agent, OriginThread: freeOrigin, TargetThread: attached,
		ActorInOriginScope: true, ActorInTargetScope: true, ActorInOrigin: false, ActorInTarget: false,
	}); ref == nil || ref.Status != 403 {
		t.Fatalf("sibling thread must not detach another attached thread, got %v", ref)
	}
}

func TestCanEditAttachedDeckAndArchiveRules(t *testing.T) {
	if ref := CanEditAttachedDeck(EditAttachedDeckInput{IsOrigin: true, AccessMode: DeckAccessModeRead, OriginHasActiveGateway: true}); ref != nil {
		t.Fatalf("origin thread must be editable, got %v", ref)
	}
	if ref := CanEditAttachedDeck(EditAttachedDeckInput{IsOrigin: false, AccessMode: DeckAccessModeRead, OriginThreadID: 2479}); ref == nil || ref.Status != 403 || ref.Code != apiv3.CodeDeckReadOnly {
		t.Fatalf("readonly attachment must fail 403 deck_readonly, got %v", ref)
	}
	if ref := CanEditAttachedDeck(EditAttachedDeckInput{IsOrigin: false, AccessMode: DeckAccessModeEdit, OriginThreadID: 2479, OriginHasActiveGateway: true}); ref == nil || ref.Status != 403 || ref.Code != apiv3.CodeOriginHasGuest {
		t.Fatalf("attachment from active-gateway origin must fail 403 origin_has_guest, got %v", ref)
	}
	if ref := CanEditAttachedDeck(EditAttachedDeckInput{IsOrigin: false, AccessMode: DeckAccessModeEdit, OriginThreadID: 2479, OriginHasActiveGateway: false}); ref != nil {
		t.Fatalf("editable attachment without gateway must succeed, got %v", ref)
	}

	if ref := CanArchiveDeckInThread(true, 2479); ref != nil {
		t.Fatalf("archive on origin must succeed, got %v", ref)
	}
	if ref := CanArchiveDeckInThread(false, 2479); ref == nil || ref.Status != 409 || ref.Code != apiv3.CodeCannotArchiveAttached {
		t.Fatalf("archive on attached thread must fail 409 cannot_archive_attached, got %v", ref)
	}
}

func TestFilterDeckRemarksForGatewayAndScopeHelper(t *testing.T) {
	remarks := []BlockRemark{
		{ID: 1, ThreadID: 2479, Body: "From origin with guest"},
		{ID: 2, ThreadID: 3958, Body: "Internal sub-agent remark"},
		{ID: 3, ThreadID: 2479, Body: "Owner remark in origin"},
	}
	filtered := FilterDeckRemarksForGateway(remarks, 2479)
	if len(filtered) != 2 || filtered[0].ID != 1 || filtered[1].ID != 3 {
		t.Fatalf("gateway remark filter leaked internal remarks: %+v", filtered)
	}

	actor := Actor{Kind: ActorSession, UserID: 10, AgentID: 100, SessionID: 1000}
	if !IsThreadInSessionScope(actor, ThreadSummary{Scope: ThreadScopePersonal, OwnerUserID: int64Ptr(10)}, false) {
		t.Fatal("same-owner personal thread must be in scope")
	}
	if IsThreadInSessionScope(actor, ThreadSummary{Scope: ThreadScopePersonal, OwnerUserID: int64Ptr(20)}, false) {
		t.Fatal("other-owner personal thread must be out of scope")
	}
	if IsThreadInSessionScope(actor, ThreadSummary{Scope: ThreadScopeTeam, TeamID: int64Ptr(5)}, false) {
		t.Fatal("team thread without team scope must be out of scope")
	}
	if !IsThreadInSessionScope(actor, ThreadSummary{Scope: ThreadScopeTeam, TeamID: int64Ptr(5)}, true) {
		t.Fatal("team thread with team scope must be in scope")
	}

	instr := AppendAttachedDocsToInstruction("Brief text", 3958, []AttachedDocSummary{
		{ID: 1663, Title: "Audit", AccessMode: DeckAccessModeRead},
	})
	if !strings.Contains(instr, "odea doc 3958 1663") || !strings.Contains(instr, "(read-only)") {
		t.Fatalf("unexpected instruction with attached docs: %q", instr)
	}
}

func TestCanChangeDeckAttachmentAccessMode(t *testing.T) {
	ownerID := int64(10)
	human := Actor{Kind: ActorOperator, UserID: ownerID}
	agent := Actor{Kind: ActorSession, UserID: ownerID, AgentID: 100, SessionID: 1000}
	guest := Actor{Kind: ActorGateway, GatewayID: 1, GatewayThreadID: 1}
	freeOrigin := ThreadDeckPolicy{ID: 1, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID)}
	closedOrigin := ThreadDeckPolicy{ID: 2, Scope: ThreadScopePersonal, Access: ThreadAccessInvitation, OwnerUserID: int64Ptr(ownerID)}

	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: human, OriginThread: freeOrigin, ActorInOriginScope: true,
	}); ref != nil {
		t.Fatalf("human operator in scope should change mode, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: human, OriginThread: freeOrigin, TargetIsOrigin: true, ActorInOriginScope: true,
	}); ref == nil || ref.Status != 409 || ref.Code != apiv3.CodeAlreadyOrigin {
		t.Fatalf("changing origin mode must fail 409 already_origin, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: agent, OriginThread: freeOrigin, ActorInOriginScope: true, ActorInOrigin: false, ActorCanEditDeck: true,
	}); ref == nil || ref.Status != 403 {
		t.Fatalf("attached-only agent must not change mode, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: agent, OriginThread: freeOrigin, ActorInOriginScope: true, ActorInOrigin: true, ActorCanEditDeck: true,
	}); ref != nil {
		t.Fatalf("origin editor should change mode on free origin, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: agent, OriginThread: closedOrigin, ActorInOriginScope: true, ActorInOrigin: true, ActorIsOriginCreator: false, ActorCanEditDeck: true,
	}); ref == nil || ref.Status != 403 || ref.Code != apiv3.CodeClosedOriginAttachForbidden {
		t.Fatalf("closed origin non-creator must be refused changing mode, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: guest, OriginThread: freeOrigin, ActorInOriginScope: true,
	}); ref == nil || ref.Status != 403 {
		t.Fatalf("guest must be refused changing mode, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: agent, OriginThread: freeOrigin, TargetThreadHasActiveGateway: true, NewAccessMode: DeckAccessModeEdit,
		ActorInOriginScope: true, ActorInOrigin: true, ActorCanEditDeck: true,
	}); ref == nil || ref.Status != 403 || ref.Code != apiv3.CodeGuestThreadHumanOnly {
		t.Fatalf("agent granting edit on guest thread must fail 403 guest_thread_human_only, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: human, OriginThread: freeOrigin, TargetThreadHasActiveGateway: true, NewAccessMode: DeckAccessModeEdit,
		ActorInOriginScope: true,
	}); ref != nil {
		t.Fatalf("human operator granting edit on guest thread should succeed, got %v", ref)
	}
	if ref := CanChangeDeckAttachmentAccessMode(ChangeDeckAccessModeInput{
		Actor: agent, OriginThread: freeOrigin, TargetThreadHasActiveGateway: true, NewAccessMode: DeckAccessModeRead,
		ActorInOriginScope: true, ActorInOrigin: true, ActorCanEditDeck: true,
	}); ref != nil {
		t.Fatalf("origin editor downgrading guest thread to read-only should succeed, got %v", ref)
	}
}

func TestFilterDeckRemarksByReadableThreads(t *testing.T) {
	remarks := []BlockRemark{
		{ID: 1, ThreadID: 10, Body: "team public"},
		{ID: 2, ThreadID: 20, Body: "private team thread"},
		{ID: 3, ThreadID: 10, Body: "team public 2"},
	}
	got := FilterDeckRemarksByReadableThreads(remarks, map[int64]bool{10: true})
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Fatalf("unexpected readable remarks: %+v", got)
	}
	if failClosed := FilterDeckRemarksByReadableThreads(remarks, nil); len(failClosed) != 0 {
		t.Fatalf("nil readable map must fail closed, got %+v", failClosed)
	}

	proposals := []BlockProposal{
		{ID: 10, ThreadID: 10, Operation: "edit"},
		{ID: 20, ThreadID: 20, Operation: "edit"},
	}
	gotProps := FilterBlockProposalsByReadableThreads(proposals, map[int64]bool{10: true})
	if len(gotProps) != 1 || gotProps[0].ID != 10 {
		t.Fatalf("unexpected readable proposals: %+v", gotProps)
	}
	if failClosedProps := FilterBlockProposalsByReadableThreads(proposals, nil); len(failClosedProps) != 0 {
		t.Fatalf("nil readable map must fail closed for proposals, got %+v", failClosedProps)
	}
}

func TestNormalizeAttachAudience(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		fail bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"human", "human", false},
		{"HUMAN", "human", false},
		{"agents", "", true},
		{"agent", "", true},
		{"everyone", "", true},
	} {
		got, ref := NormalizeAttachAudience(tc.raw)
		if tc.fail {
			if ref == nil || ref.Status != 422 || ref.Code != apiv3.CodeInvalidField {
				t.Errorf("NormalizeAttachAudience(%q): expected 422 invalid_field, got (%q, %v)", tc.raw, got, ref)
			}
			continue
		}
		if ref != nil || got != tc.want {
			t.Errorf("NormalizeAttachAudience(%q) = (%q, %v), want (%q, nil)", tc.raw, got, ref, tc.want)
		}
	}
}

func TestCanAttachDeck_AgentsDocInHumanThreadGuardrail(t *testing.T) {
	ownerID := int64(10)
	humanActor := Actor{Kind: ActorOperator, UserID: ownerID, UserLogin: "owner"}
	agentActor := Actor{Kind: ActorSession, UserID: ownerID, AgentID: 100, SessionID: 1000}

	origin := ThreadDeckPolicy{ID: 1, State: ThreadStateClosed, Scope: ThreadScopePersonal, Access: ThreadAccessInvitation, OwnerUserID: int64Ptr(ownerID), CreatedBy: 100}
	humanTarget := ThreadDeckPolicy{ID: 2, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID), CreatedBy: 100, HasHumanParticipant: true}
	agentOnlyTarget := ThreadDeckPolicy{ID: 3, State: ThreadStateOpen, Scope: ThreadScopePersonal, Access: ThreadAccessFree, OwnerUserID: int64Ptr(ownerID), CreatedBy: 100, HasHumanParticipant: false}

	t.Run("session attaching agents doc to human thread without flag returns 409 pre-flight", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: agentActor, OriginThread: origin, TargetThread: humanTarget,
			DeckAudience:       "agents",
			ActorInOriginScope: true, ActorInTargetScope: true,
			ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
		})
		if ref == nil {
			t.Fatal("expected 409 refusal, got nil")
		}
		if ref.Status != 409 || ref.Code != apiv3.CodeAgentsDocInHumanThread {
			t.Fatalf("got %d/%s, want 409/%s", ref.Status, ref.Code, apiv3.CodeAgentsDocInHumanThread)
		}
		if !errors.Is(ref, ErrPreFlightRequired) {
			t.Fatalf("expected ErrPreFlightRequired, got %v", ref.Kind)
		}
		if !strings.Contains(ref.WhatToDo, "--for human") || !strings.Contains(ref.WhatToDo, "--confirm") {
			t.Fatalf("what_to_do must guide caller with --for human and --confirm, got %q", ref.WhatToDo)
		}
	})

	t.Run("operator attaching agents doc to human thread without flag also returns 409", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: humanActor, OriginThread: origin, TargetThread: humanTarget,
			DeckAudience:       "agents",
			ActorInOriginScope: true, ActorInTargetScope: true,
		})
		if ref == nil || ref.Status != 409 || ref.Code != apiv3.CodeAgentsDocInHumanThread {
			t.Fatalf("got %v, want 409/%s", ref, apiv3.CodeAgentsDocInHumanThread)
		}
	})

	t.Run("confirm=true allows keeping audience agents", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: agentActor, OriginThread: origin, TargetThread: humanTarget,
			DeckAudience: "agents", ConfirmAgentsInHumanThread: true,
			ActorInOriginScope: true, ActorInTargetScope: true,
			ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
		})
		if ref != nil {
			t.Fatalf("expected nil refusal with confirm=true, got %v", ref)
		}
	})

	t.Run("audience=human allows atomic promotion", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: agentActor, OriginThread: origin, TargetThread: humanTarget,
			DeckAudience: "agents", PromoteAudience: "human",
			ActorInOriginScope: true, ActorInTargetScope: true,
			ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
		})
		if ref != nil {
			t.Fatalf("expected nil refusal with audience=human, got %v", ref)
		}
	})

	t.Run("agents doc into agent-only thread allowed without flag", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: agentActor, OriginThread: origin, TargetThread: agentOnlyTarget,
			DeckAudience:       "agents",
			ActorInOriginScope: true, ActorInTargetScope: true,
			ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
		})
		if ref != nil {
			t.Fatalf("expected nil refusal for agent-only target thread, got %v", ref)
		}
	})

	t.Run("human doc into human thread allowed without flag", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: agentActor, OriginThread: origin, TargetThread: humanTarget,
			DeckAudience:       "human",
			ActorInOriginScope: true, ActorInTargetScope: true,
			ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: true,
		})
		if ref != nil {
			t.Fatalf("expected nil refusal for human doc, got %v", ref)
		}
	})

	t.Run("authorization refusal takes precedence over 409 guardrail", func(t *testing.T) {
		ref := CanAttachDeck(AttachDeckInput{
			Actor: agentActor, OriginThread: origin, TargetThread: humanTarget,
			DeckAudience:       "agents",
			ActorInOriginScope: true, ActorInTargetScope: true,
			ActorInOrigin: true, ActorInTarget: true, ActorIsOriginCreator: false,
		})
		if ref == nil || ref.Status != 403 || ref.Code != apiv3.CodeClosedOriginAttachForbidden {
			t.Fatalf("expected 403 closed_origin_attach_forbidden before 409 guardrail, got %v", ref)
		}
	})
}
