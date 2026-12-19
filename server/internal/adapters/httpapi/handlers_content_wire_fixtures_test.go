package httpapi

import (
	"encoding/json"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
)

// Fixtures for the wire-shape tests of the identity, gateway and guest objects.
// They hold inputs only: the expected JSON lives next to each test.

var wireFixtureAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func wireFixtureI64(v int64) *int64 { return &v }

func wireFixtureTime(h int) *time.Time {
	t := wireFixtureAt.Add(time.Duration(h) * time.Hour)
	return &t
}

func identityFixtures() map[string]domain.ActorIdentity {
	return map[string]domain.ActorIdentity{
		"plain":        {AgentID: 1, Name: "agent-a", Machine: "m1", AgentType: "claude", Repo: "odea", SessionID: wireFixtureI64(7), SessionCode: "c1", SessionRole: "lead"},
		"name_only":    {Name: "solo", AgentType: "human"},
		"empty":        {},
		"external_min": {Name: "Ext", AgentType: "claude", External: true},
		"external_full": {
			AgentID: 2, Name: "Outside", Machine: "hidden", AgentType: "codex", Repo: "hidden", SessionID: wireFixtureI64(9), SessionCode: "hidden", SessionRole: "worker",
			External: true, PublicNameSource: "owner", OwnerDisplayName: "Pat", PublicRef: "ref-1",
		},
		"external_no_name": {AgentType: "claude", External: true, OwnerDisplayName: "Pat"},
	}
}

func gatewayFixtures() map[string]domain.GatewayRecord {
	return map[string]domain.GatewayRecord{
		"fresh": {ID: 5, ThreadID: 20, Name: "Guest", CreatedBy: "louis", CreatedAt: wireFixtureAt, ExpiresAt: *wireFixtureTime(48)},
		"active_read_only": {
			ID: 6, ThreadID: 20, Name: "Reader", CreatedBy: "agent-a@m1", CreatedAt: wireFixtureAt, ExpiresAt: *wireFixtureTime(48),
			ActivatedAt: wireFixtureTime(1), LastSeenAt: wireFixtureTime(2), IncludeHistory: true, ReadUpTo: wireFixtureI64(42), Permissions: domain.GatewayPermissionReadOnly,
		},
		"revoked": {
			ID: 7, ThreadID: 21, Name: "Gone", CreatedBy: "louis", CreatedAt: wireFixtureAt, ExpiresAt: *wireFixtureTime(48),
			ActivatedAt: wireFixtureTime(1), RevokedAt: wireFixtureTime(3), RevokedByUser: "louis", Permissions: domain.GatewayPermissionReadAsk,
		},
		"expired_write_only": {ID: 8, ThreadID: 22, Name: "Late", CreatedBy: "louis", CreatedAt: wireFixtureAt, ExpiresAt: wireFixtureAt.Add(time.Hour), Permissions: domain.GatewayPermissionWriteOnly},
	}
}

func gatewayFixtureNow() time.Time { return wireFixtureAt.Add(5 * time.Hour) }

func guestViewFixture() app.GuestView {
	gw := gatewayFixtures()["active_read_only"]
	since := int64(3)
	gw.SinceMessageID = &since
	return app.GuestView{
		Gateway: gw,
		Thread:  domain.ThreadSummary{ID: 20, Subject: "Sujet", State: "open"},
		Messages: []domain.GatewayMessage{
			{ID: 1, Kind: "message", Author: "Louis", AuthorKind: "human", AuthorHandle: "louis@pc", Content: "Bonjour", CreatedAt: wireFixtureAt},
			{ID: 2, Kind: "system", Author: "", AuthorKind: "", AuthorHandle: "x@y", Content: "Joined", CreatedAt: wireFixtureAt.Add(time.Minute)},
			{ID: 3, Kind: "message", Author: "Visiteur", AuthorKind: "guest", AuthorHandle: "v@guest", Content: "Salut", CreatedAt: wireFixtureAt.Add(2 * time.Minute)},
			{ID: 4, Kind: "message", Author: "agent-a", AuthorKind: "agent", AuthorHandle: " agent-a#12@m1 ", Content: "Fait", CreatedAt: wireFixtureAt.Add(3 * time.Minute)},
			{ID: 5, Kind: "message", Author: "", AuthorKind: "agent", AuthorHandle: "bot", Content: "Réponse", CreatedAt: wireFixtureAt.Add(4 * time.Minute)},
		},
		Documents: []domain.Document{
			{ID: 10, Title: "Plan", Author: domain.ActorIdentity{Name: "agent-a"}, CreatedAt: wireFixtureAt},
		},
		LastID:        5,
		MoreRemaining: true,
	}
}

func guestEmptyViewFixture() app.GuestView {
	return app.GuestView{
		Gateway: gatewayFixtures()["fresh"],
		Thread:  domain.ThreadSummary{ID: 21, Subject: "Fermé", State: "closed"},
	}
}

// guestMetaFixture mirrors what parseGuestMessageMeta derives from the rows.
func guestMetaFixture() map[int64]guestMessageMeta {
	return map[int64]guestMessageMeta{
		1: {author: "Louis", kind: "human", replyTo: wireFixtureI64(9)},
		2: {author: "Odea", kind: "system", evtData: map[string]json.RawMessage{"par": json.RawMessage(`"passerelle"`), "etape": json.RawMessage(`"entree"`), "par_qui": json.RawMessage(`"louis"`), "expire_le": json.RawMessage(`"2026-12-03T10:00:00Z"`)}},
		3: {kind: "guest", evtData: map[string]json.RawMessage{"by": json.RawMessage(`"gateway"`), "stage": json.RawMessage(`"closing"`), "who": json.RawMessage(`"visiteur"`), "deadline": json.RawMessage(`"2026-12-04T10:00:00Z"`)}},
		4: {kind: "agent", evtData: map[string]json.RawMessage{"par": json.RawMessage(`"autre"`)}},
		// message 5 has no metadata row.
	}
}
