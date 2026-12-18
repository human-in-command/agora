package domain

import (
	"testing"
	"time"
)

func TestEvaluateMessageNotReceived(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	laggingSince := now.Add(-12 * time.Minute)
	online := now.Add(-time.Minute)

	nominal := MessageNotReceivedInput{
		LastSeenAt:   online,
		LaggingSince: &laggingSince,
		Level:        DeliveryLevelWaiting,
	}

	if lag, behind := EvaluateMessageNotReceived(nominal, now, DefaultNotReceivedMaxOnlineAge, DefaultNotReceivedMinLag); !behind || lag != 12*time.Minute {
		t.Fatalf("nominal: lag=%v behind=%v, want 12m true", lag, behind)
	}

	cases := map[string]MessageNotReceivedInput{
		"machine offline":    {LastSeenAt: now.Add(-6 * time.Minute), LaggingSince: &laggingSince, Level: DeliveryLevelWaiting},
		"no heartbeat":       {LaggingSince: &laggingSince, Level: DeliveryLevelWaiting},
		"no lagging message": {LastSeenAt: now.Add(-time.Minute), Level: DeliveryLevelWaiting},
		"lag too short": func() MessageNotReceivedInput {
			recent := now.Add(-2 * time.Minute)
			return MessageNotReceivedInput{LastSeenAt: now.Add(-time.Minute), LaggingSince: &recent, Level: DeliveryLevelWaiting}
		}(),
		"read": {LastSeenAt: online, LaggingSince: &laggingSince, Level: DeliveryLevelRead},
	}
	for name, input := range cases {
		if _, behind := EvaluateMessageNotReceived(input, now, DefaultNotReceivedMaxOnlineAge, DefaultNotReceivedMinLag); behind {
			t.Errorf("%s: behind=true, want false", name)
		}
	}
}

func TestEvaluateMessageNotReceivedDeliveryLevels(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	online := now.Add(-time.Minute)

	minLag := DefaultNotReceivedMinLag
	t1 := now.Add(-1 * time.Minute)
	t2 := now.Add(-2 * time.Minute)
	t10 := now.Add(-10 * time.Minute)
	t20 := now.Add(-20 * time.Minute)
	t50 := now.Add(-50 * time.Minute)

	mk := func(level DeliveryLevel, lastBusyAt *time.Time, lagSince, lastSeenAt time.Time) MessageNotReceivedInput {
		return MessageNotReceivedInput{
			LastSeenAt:   lastSeenAt,
			LaggingSince: &lagSince,
			Level:        level,
			LastBusyAt:   lastBusyAt,
		}
	}

	cases := map[string]struct {
		in      MessageNotReceivedInput
		wantLag time.Duration
		want    bool
	}{
		// delivered · agent busy is never a failure, whatever the age.
		"delivered busy": {in: mk(DeliveryLevelBusy, nil, t50, online), want: false},
		// delivered to an agent at rest: count from the return to rest.
		"delivered at rest return recent": {in: mk(DeliveryLevelDelivered, &t1, t50, online), want: false},
		// delivered to an agent at rest, message arrived after the return to rest.
		"delivered at rest message after return": {in: mk(DeliveryLevelDelivered, &t20, t10, online), wantLag: 10 * time.Minute, want: true},
		// delivered to an agent at rest, returned to rest 1 min ago: not at threshold yet.
		"delivered at rest returned 1 min ago": {in: mk(DeliveryLevelDelivered, &t1, t1, online), want: false},
		// waiting (never delivered): count from creation, even while busy.
		"waiting busy":    {in: mk(DeliveryLevelWaiting, nil, t10, online), wantLag: 10 * time.Minute, want: true},
		"waiting at rest": {in: mk(DeliveryLevelWaiting, nil, t10, online), wantLag: 10 * time.Minute, want: true},
		// waiting, too recent.
		"waiting recent": {in: mk(DeliveryLevelWaiting, nil, t2, online), want: false},
		// offline: never a failure.
		"offline": {in: mk(DeliveryLevelWaiting, nil, t50, now.Add(-6*time.Minute)), want: false},
	}
	for name, tc := range cases {
		if lag, behind := EvaluateMessageNotReceived(tc.in, now, DefaultNotReceivedMaxOnlineAge, minLag); behind != tc.want {
			t.Errorf("%s: behind=%v lag=%v, want behind=%v", name, behind, lag, tc.want)
		} else if tc.want && lag != tc.wantLag {
			t.Errorf("%s: lag=%v, want %v", name, lag, tc.wantLag)
		}
	}
}

func TestMessageDeliveryLevel(t *testing.T) {
	t.Parallel()

	mk := func(msgID, receivedUpto, readsFrom, inboxCursor int64, busy bool) MessageDeliveryInput {
		return MessageDeliveryInput{
			MessageID:      msgID,
			ReceivedUpto:   receivedUpto,
			ReadsFrom:      readsFrom,
			InboxMsgCursor: inboxCursor,
			Busy:           busy,
		}
	}

	cases := map[string]struct {
		in   MessageDeliveryInput
		want DeliveryLevel
	}{
		"read":                  {in: mk(100, 100, 0, 0, false), want: DeliveryLevelRead},
		"delivered, not busy":   {in: mk(100, 99, 0, 99, false), want: DeliveryLevelDelivered},
		"delivered, busy":       {in: mk(100, 99, 0, 99, true), want: DeliveryLevelBusy},
		"waiting":               {in: mk(100, 99, 0, 100, false), want: DeliveryLevelWaiting},
		"waiting, below cursor": {in: mk(100, 99, 0, 200, true), want: DeliveryLevelWaiting},
		"below reads_from":      {in: mk(50, 40, 60, 0, false), want: DeliveryLevelWaiting},
	}
	for name, tc := range cases {
		if got := MessageDeliveryLevel(tc.in); got != tc.want {
			t.Errorf("%s: got %s, want %s", name, got, tc.want)
		}
	}
}

func TestSessionBusy(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	inTurn := true
	notInTurn := false

	cases := map[string]struct {
		in   PresenceFacts
		want bool
	}{
		"fresh working activity":             {in: PresenceFacts{ActivityState: "working", LastSeenAt: now}, want: true},
		"french working activity alias":      {in: PresenceFacts{ActivityState: "travaille", LastSeenAt: now}, want: true},
		"stale working activity":             {in: PresenceFacts{ActivityState: "working", ActivityAt: ptrTime(now.Add(-15 * time.Minute)), LastSeenAt: now}, want: false},
		"ended session never goes stale":     {in: PresenceFacts{ActivityState: "working", ActivityAt: ptrTime(now.Add(-15 * time.Minute)), LastSeenAt: now, Ended: true}, want: true},
		"fresh in_turn":                      {in: PresenceFacts{InTurn: &inTurn, ActivityState: "idle", LastSeenAt: now}, want: true},
		"stale in_turn":                      {in: PresenceFacts{InTurn: &inTurn, ActivityState: "idle", LastSeenAt: now.Add(-10 * time.Minute)}, want: false},
		"in_turn without LastSeenAt":         {in: PresenceFacts{InTurn: &inTurn, ActivityState: "idle"}, want: false},
		"alive_busy pulse alone is not busy": {in: PresenceFacts{ActivityState: "idle", LastSeenAt: now}, want: false},
		"not in turn":                        {in: PresenceFacts{InTurn: &notInTurn, ActivityState: "idle", LastSeenAt: now}, want: false},
		"no presence":                        {in: PresenceFacts{}, want: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := SessionBusy(tc.in, now); got != tc.want {
				t.Fatalf("SessionBusy = %v, want %v", got, tc.want)
			}
		})
	}
}

func ptrTime(v time.Time) *time.Time { return &v }
