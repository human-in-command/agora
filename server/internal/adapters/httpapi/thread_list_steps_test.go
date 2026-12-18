package httpapi

import (
	"testing"

	"agora/server/internal/domain"
)

func TestAnnouncementToJSONSteps(t *testing.T) {
	agent, sess, other := int64(5), int64(9), int64(10)
	actor := domain.Actor{UserID: 1, AgentID: agent, SessionID: sess}
	human := agentIdentityRow{AgentID: agent, OwnerUserID: 1, AgentType: "human", Handle: "louis@agora"}
	known := map[int64]agentIdentityRow{agent: human}

	open := announcementToJSON(actor, announcementRow{msgID: 1, teamID: 2}, known, nil)
	if open.State != "open" || open.TakenBy != nil || open.Mine {
		t.Errorf("open: %+v", open)
	}
	mine := announcementToJSON(actor, announcementRow{msgID: 1, takenByAgent: &agent, takenBySession: &sess}, known, nil)
	if mine.State != "taken" || !mine.Mine {
		t.Errorf("taken by the caller's session: %+v", mine)
	}
	otherSession := announcementToJSON(actor, announcementRow{msgID: 1, takenByAgent: &agent, takenBySession: &other}, known, nil)
	if otherSession.Mine {
		t.Errorf("another session of the same agent must not be mine: %+v", otherSession)
	}
	ownHuman := announcementToJSON(domain.Actor{UserID: 1}, announcementRow{msgID: 1, takenByAgent: &agent}, known, nil)
	if !ownHuman.Mine {
		t.Errorf("own human agent without a session must be mine: %+v", ownHuman)
	}
	unknown := announcementToJSON(actor, announcementRow{msgID: 1, takenByAgent: &agent, takenBySession: &sess}, nil, nil)
	if _, ok := unknown.TakenBy.(announcementTakenBySession); !ok {
		t.Errorf("unknown taker must be reduced to its session: %+v", unknown)
	}
}

func TestThreadListEntryMode(t *testing.T) {
	cases := []struct {
		name   string
		th     domain.ThreadDetail
		caller bool
		want   string
	}{
		{"participant", domain.ThreadDetail{Scope: "team"}, true, "participant"},
		{"team", domain.ThreadDetail{Scope: "team"}, false, "team"},
		{"free", domain.ThreadDetail{Access: "free"}, false, "free"},
		{"request", domain.ThreadDetail{Access: "invitation"}, false, "request"},
	}
	for _, c := range cases {
		if got := threadListEntryMode(c.th, c.caller); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
