package httpapi

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

func computeOverviewPeriod(now time.Time, windowH int) (windowStart time.Time, bucketMin int, buckets int, sinceVal *string) {
	alignGrid := func(bMin, count int) time.Time {
		stepSec := int64(bMin * 60)
		gridUnix := (now.UTC().Unix() / stepSec) * stepSec
		gridNow := time.Unix(gridUnix, 0).UTC()
		return gridNow.Add(-time.Duration((count-1)*bMin) * time.Minute)
	}
	switch windowH {
	case 3:
		return alignGrid(5, 36), 5, 36, nil
	case 24:
		return alignGrid(30, 48), 30, 48, nil
	case 168:
		return alignGrid(240, 42), 240, 42, nil
	case 720:
		ws := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
		return ws, 1440, 30, ptrOf(ws.Format(time.RFC3339))
	default:
		if windowH <= 0 {
			return alignGrid(5, 36), 5, 36, nil
		}
		bMin := 5
		cnt := (windowH * 60) / bMin
		if cnt <= 0 {
			cnt = 36
		}
		return alignGrid(bMin, cnt), bMin, cnt, nil
	}
}

type overviewSessRow struct {
	id, agentID, machineID, ownerUserID    int64
	ownerDisplayName, code, role           string
	handle, agentName, repo, agentType     string
	startedAt, lastSeenAt                  time.Time
	endedAt                                *time.Time
	wakeMode                               string
	model, reasoning, delivBlocked         *string
	deliverer                              *string
	delivererAt, heartbeatAt               *time.Time
	ctxUsed, ctxMax                        *int
	mNature, mState, mReason               *string
	mMeasuredAt, mMeasuredFor              *time.Time
	relaunchOf, toolAccountID              *int64
	machine, accountProvider, accountLabel string
	hibernated                             bool
	hibernatedAt                           *time.Time
}

type overviewSessThCount struct {
	threadID int64
	count    int
	recent   int
}

type overviewThreadRow struct {
	id             int64
	subj           string
	state          string
	thType         string
	lastAct        time.Time
	scope          string
	teamID         *int64
	teamVisibility string
	teamName       string
	orgName        string
}

type overviewThMsgRow struct {
	ts               time.Time
	sCode            string
	aID              *int64
	aType            string
	aName            string
	mName            string
	ownerUserID      int64
	ownerDisplayName string
}

type overviewLast3Row struct {
	tid, mid, agentID, authorOwner int64
	aCode                          *string
	aName, aType, summary, excerpt string
	ts                             time.Time
}

type overviewExtAuthor struct {
	name             string
	owner            string
	agentType        string
	publicNameSource string
	human            bool
	messages         int
}

type overviewHumRow struct {
	aid      int64
	handle   string
	name     string
	mach     string
	repo     string
	lastSeen time.Time
}

func (rt *Router) buildUIOverviewJSON(ctx context.Context, actor domain.Actor, windowH int) uiOverviewResponse {
	if windowH < 0 {
		windowH = 3
	}
	const silentDeadMin = 30
	timer := stageTimerFromContext(ctx)
	now := rt.deps.Clock.Now().UTC()
	recentCutoff := now.Add(-10 * time.Minute)
	presenceCut := now.Add(-time.Duration(silentDeadMin) * time.Minute)
	allTime := windowH == 0

	windowStart, bucketMin, buckets, sinceVal := rt.overviewWindowBounds(ctx, actor, windowH, now, allTime)
	series := make([]int, buckets)
	sessionsOut := make([]uiOverviewSession, 0)
	threadsOut := make([]uiOverviewThread, 0)
	humansOut := make([]uiOverviewHuman, 0)
	guestsOut := make([]uiOverviewGuest, 0)
	availData := overviewSharingData{
		liaisonsBySession: make(map[int64][]uiOverviewSessionLiaison),
		topLevelLiaisons:  make([]uiOverviewLiaison, 0),
		agentsByTeam:      make(map[int64][]uiOverviewTeamAgent),
	}
	sharedThreadsByTeam := make(map[int64][]overviewSharedThreadSummary)
	orgsOut := make([]uiOverviewOrg, 0)
	teamsOut := make([]uiOverviewTeam, 0)
	sharingSummary := uiOverviewSharing{
		Active:        false,
		Organizations: orgsOut,
		Teams:         teamsOut,
	}

	totalMsgs := 0
	openThreadsCount := 0
	listeningCount := 0
	busyCount := 0
	silentCount := 0
	var resolveChainCode func(string) string

	if rt.deps.DB != nil && actor.UserID > 0 {
		availData = rt.loadOverviewAvailabilities(ctx, actor.UserID, now)
		// Count non-system messages in window and aggregate directly into series buckets in SQL.
		series, totalMsgs = rt.loadOverviewWindowSeries(ctx, actor, series, windowStart, buckets, bucketMin)

		timer.mark("window_series")

		// Load repo color slots and optional custom colors for the current user.
		repoSlots, repoColors := rt.loadRepoColorSlots(ctx, actor.UserID)

		timer.mark("repo_colors")

		sessionsOut, listeningCount, busyCount, silentCount, resolveChainCode = rt.loadOverviewSessions(ctx, actor, availData, now, presenceCut, windowStart, recentCutoff, allTime, repoSlots, repoColors, timer)
		timer.mark("sessions")

		threadsOut, openThreadsCount = rt.loadOverviewThreads(ctx, actor, now, recentCutoff, windowStart, allTime, buckets, bucketMin, resolveChainCode, sharedThreadsByTeam, timer)
		timer.mark("threads")

		humansOut = rt.loadOverviewHumans(ctx, actor, windowStart, recentCutoff, timer)
		timer.mark("humans")

		guestsOut, sharingSummary, orgsOut, teamsOut = rt.loadOverviewGuestsSharing(ctx, actor, now, windowStart, recentCutoff, availData, sharedThreadsByTeam, sessionsOut, threadsOut, timer)
		timer.mark("guests_sharing")

	}

	return uiOverviewResponse{
		Window: uiOverviewWindow{
			H:         windowH,
			BucketMin: bucketMin,
			Buckets:   buckets,
			Since:     sinceVal,
			Series:    series,
			Recent: uiOverviewRecentMeta{
				BucketMin: 5,
				Buckets:   24,
			},
			Counts: uiOverviewCounts{
				Messages:  totalMsgs,
				Threads:   openThreadsCount,
				Listening: listeningCount,
				Silent:    silentCount,
				Busy:      busyCount,
				Humans:    len(humansOut),
				Guests:    len(guestsOut),
			},
			Thresholds: uiOverviewThresholds{
				ThreadActiveMin: 10,
				ThreadIdleMin:   60,
				PulseWindowS:    45,
				SilentDeadMin:   silentDeadMin,
				RecentMin:       10,
			},
			Sessions: sessionsOut,
			Threads:  threadsOut,
			Humans:   humansOut,
			Guests:   guestsOut,
		},
		Liaisons:      availData.topLevelLiaisons,
		Sharing:       sharingSummary,
		Organizations: orgsOut,
		Teams:         teamsOut,
		WindowS:       45,
	}
}
