package httpapi

import (
	"agora/server/internal/domain"
	"context"
	"sort"
	"time"
)

func (rt *Router) loadOverviewHumans(ctx context.Context, actor domain.Actor, windowStart, recentCutoff time.Time, timer *stageTimer) (humansOut []uiOverviewHuman) {
	// Load humans.
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT a.id, CASE WHEN a.agent_type IN ('human', 'humain') THEN a.name || '@agora' ELSE a.name || '@' || m.name END, a.name, m.name, COALESCE(NULLIF(a.repo, ''), 'aucun'), a.last_seen_at
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		WHERE a.user_id = $1 AND a.agent_type IN ('human', 'humain')
		ORDER BY a.id ASC
	`, actor.UserID); err == nil {

		var hList []overviewHumRow
		var hIDs []int64
		for rows.Next() {
			var hr overviewHumRow
			if err := rows.Scan(&hr.aid, &hr.handle, &hr.name, &hr.mach, &hr.repo, &hr.lastSeen); err == nil {
				hList = append(hList, hr)
				hIDs = append(hIDs, hr.aid)
			}
		}
		rows.Close()

		humCountsByID := make(map[int64][]humanThreadCount, len(hIDs))
		if len(hIDs) > 0 {
			if mRows, mErr := rt.deps.DB.Query(ctx, `
				SELECT author_agent, thread_id,
				       COUNT(*) AS cnt,
				       COUNT(*) FILTER (WHERE created_at >= $3) AS recent_cnt
				FROM messages
				WHERE author_agent = ANY($1::bigint[]) AND kind != 'system' AND deleted_at IS NULL AND archived_at IS NULL
				  AND created_at >= $2
				GROUP BY author_agent, thread_id
				ORDER BY author_agent ASC, thread_id ASC
			`, hIDs, windowStart, recentCutoff); mErr == nil {
				for mRows.Next() {
					var aid, tid int64
					var c, rc int
					if mRows.Scan(&aid, &tid, &c, &rc) == nil {
						humCountsByID[aid] = append(humCountsByID[aid], humanThreadCount{threadID: tid, count: c, recent: rc})
					}
				}
				mRows.Close()
			}
		}
		// The threads each human still takes part in, to flag `member` on their lines.
		humanMembers := rt.loadHumanMembers(ctx, hIDs)

		for _, hr := range hList {
			hMsgs := 0
			hRecent := 0
			for _, hc := range humCountsByID[hr.aid] {
				hMsgs += hc.count
				hRecent += hc.recent
			}
			hThreads := humanThreadEntries(hr.aid, humCountsByID[hr.aid], humanMembers)
			humansOut = append(humansOut, uiOverviewHuman{
				AgentID:    hr.aid,
				Handle:     hr.handle,
				Name:       hr.name,
				Machine:    hr.mach,
				Repo:       hr.repo,
				AgentType:  "human",
				LastSeenAt: hr.lastSeen.UTC().Format(time.RFC3339Nano),
				Messages:   hMsgs,
				Recent:     hRecent,
				Threads:    hThreads,
			})
		}
	}

	timer.mark("humans")
	return humansOut
}

func (rt *Router) loadOverviewGuestsSharing(ctx context.Context, actor domain.Actor, now, windowStart, recentCutoff time.Time, availData overviewSharingData, sharedThreadsByTeam map[int64][]overviewSharedThreadSummary, sessionsOut []uiOverviewSession, threadsOut []uiOverviewThread, timer *stageTimer) (guestsOut []uiOverviewGuest, sharingSummary uiOverviewSharing, orgsOut []uiOverviewOrg, teamsOut []uiOverviewTeam) {
	// Load active guests.
	if rows, err := rt.deps.DB.Query(ctx, `
		SELECT g.agent_id, a.name || '@' || m.name, a.name, m.name, g.name, g.thread_id,
		       a.last_seen_at, g.last_seen_at, g.previous_call_at, COALESCE(g.read_up_to, 0)
		FROM gateways g
		JOIN agents a ON a.id = g.agent_id
		JOIN machines m ON m.id = a.machine_id
		JOIN threads t ON t.id = g.thread_id
		WHERE g.revoked_at IS NULL AND g.expires_at > now() AND g.activated_at IS NOT NULL
		  AND `+userSeesThreadSQL("t", "$1")+`
		ORDER BY g.id ASC
	`, actor.UserID); err == nil {
		for rows.Next() {
			var aid, tid, readUpto int64
			var handle, aName, mach, gName string
			var aLastSeen time.Time
			var gSeenAt, gPrevCallAt *time.Time
			if err := rows.Scan(&aid, &handle, &aName, &mach, &gName, &tid, &aLastSeen, &gSeenAt, &gPrevCallAt, &readUpto); err == nil {
				guestsOut = append(guestsOut, uiOverviewGuest{
					AgentID:     aid,
					Handle:      handle,
					Name:        aName,
					Machine:     mach,
					Repo:        "aucun",
					AgentType:   "guest",
					LastSeenAt:  aLastSeen.UTC().Format(time.RFC3339Nano),
					Messages:    0,
					Recent:      0,
					Threads:     []uiOverviewGuestThread{},
					Guest:       true,
					DisplayName: gName,
					ThreadID:    tid,
					Active:      true,
					Presence:    buildGatewayPresence(gSeenAt, gPrevCallAt, readUpto, now),
				})
			}
		}
		rows.Close()
	}

	rt.addGuestVolumes(ctx, guestsOut, windowStart, recentCutoff)

	sharingSummary, orgsOut, teamsOut = rt.loadOverviewSharingSummary(ctx, actor.UserID, availData, sharedThreadsByTeam)
	rt.addOverviewContexts(ctx, actor.UserID, sessionsOut, threadsOut)
	timer.mark("guests_sharing")
	return guestsOut, sharingSummary, orgsOut, teamsOut
}

// overviewThreadAcc accumulates one thread's window statistics while scanning its messages.
type overviewThreadAcc struct {
	thMsgs, thRecent int
	sessMap          map[string]int
	sessRecentMap    map[string]int
	sessSeries       map[string][]int
	sessOrder        []string
	humMap           map[int64]*uiOverviewThreadHuman
	humOrder         []int64
	extAuthors       map[int64]*overviewExtAuthor
	thSeries         []int
	recentSeries     []int

	isTeamThread     bool
	teamID           *int64
	userID           int64
	now              time.Time
	recentCutoff     time.Time
	windowStart      time.Time
	buckets          int
	bucketMin        int
	resolveChainCode func(string) string
	extMsgPubNames   map[int64]domain.PublicAgentName
}

func newOverviewThreadAcc(ot overviewThreadRow, actor domain.Actor, now, recentCutoff, windowStart time.Time, buckets, bucketMin int, resolveChainCode func(string) string, extMsgPubNames map[int64]domain.PublicAgentName) *overviewThreadAcc {
	return &overviewThreadAcc{
		sessMap:          make(map[string]int),
		sessRecentMap:    make(map[string]int),
		sessSeries:       make(map[string][]int),
		sessOrder:        make([]string, 0),
		humMap:           make(map[int64]*uiOverviewThreadHuman),
		humOrder:         make([]int64, 0),
		extAuthors:       make(map[int64]*overviewExtAuthor),
		thSeries:         make([]int, buckets),
		recentSeries:     make([]int, 24),
		isTeamThread:     ot.scope == "team" && ot.teamID != nil,
		teamID:           ot.teamID,
		userID:           actor.UserID,
		now:              now,
		recentCutoff:     recentCutoff,
		windowStart:      windowStart,
		buckets:          buckets,
		bucketMin:        bucketMin,
		resolveChainCode: resolveChainCode,
		extMsgPubNames:   extMsgPubNames,
	}
}

// accumulate folds one message into the thread's window statistics.
func (a *overviewThreadAcc) accumulate(mr overviewThMsgRow) {
	a.thMsgs++
	isRecent := !mr.ts.Before(a.recentCutoff)
	if isRecent {
		a.thRecent++
	}
	idx := int(mr.ts.Sub(a.windowStart).Minutes()) / a.bucketMin
	if idx < 0 {
		idx = 0
	}
	if idx >= a.buckets {
		idx = a.buckets - 1
	}
	a.thSeries[idx]++
	rIdx := 23 - int(a.now.Sub(mr.ts).Minutes())/5
	if rIdx >= 0 && rIdx < 24 {
		a.recentSeries[rIdx]++
	}
	if a.isTeamThread && mr.aID != nil && mr.ownerUserID != 0 && mr.ownerUserID != a.userID {
		a.accumulateExtAuthor(mr)
	}
	if mr.sCode != "" {
		a.accumulateSessionMessage(mr, isRecent, idx)
	} else if mr.aID != nil && isHumanAgentType(mr.aType) {
		a.accumulateHumanMessage(mr, isRecent, idx)
	}
}

// accumulateExtAuthor counts a foreign author of a team thread.
func (a *overviewThreadAcc) accumulateExtAuthor(mr overviewThMsgRow) {
	ea, ok := a.extAuthors[*mr.aID]
	if !ok {
		isHum := isHumanAgentType(mr.aType)
		extName := mr.aName
		pubSrc := ""
		if isHum {
			if mr.ownerDisplayName != "" {
				extName = mr.ownerDisplayName
			}
		} else if !domain.IsGuestAgentType(mr.aType) {
			if pn, ok := a.extMsgPubNames[*mr.aID]; ok {
				extName = pn.Name
				pubSrc = pn.Source
			} else {
				pn := domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
					OwnerDisplayName: mr.ownerDisplayName,
					AgentType:        mr.aType,
				})
				extName = pn.Name
				pubSrc = pn.Source
			}
		}
		ea = &overviewExtAuthor{
			name:             extName,
			owner:            mr.ownerDisplayName,
			agentType:        mr.aType,
			publicNameSource: pubSrc,
			human:            isHum,
		}
		a.extAuthors[*mr.aID] = ea
	}
	ea.messages++
}

// accumulateSessionMessage folds a session-authored message into the session lines.
func (a *overviewThreadAcc) accumulateSessionMessage(mr overviewThMsgRow, isRecent bool, idx int) {
	foldedCode := a.resolveChainCode(mr.sCode)
	if _, ok := a.sessMap[foldedCode]; !ok {
		a.sessOrder = append(a.sessOrder, foldedCode)
		a.sessSeries[foldedCode] = make([]int, a.buckets)
	}
	a.sessMap[foldedCode]++
	if isRecent {
		a.sessRecentMap[foldedCode]++
	}
	a.sessSeries[foldedCode][idx]++
}

// accumulateHumanMessage folds a human-authored message into the human lines.
func (a *overviewThreadAcc) accumulateHumanMessage(mr overviewThMsgRow, isRecent bool, idx int) {
	entry, ok := a.humMap[*mr.aID]
	if !ok {
		hSeries := make([]int, a.buckets)
		hName := mr.aName
		if mr.ownerDisplayName != "" {
			hName = mr.ownerDisplayName
		}
		entry = &uiOverviewThreadHuman{
			AgentID:  *mr.aID,
			Handle:   mr.aName + "@agora",
			Name:     hName,
			Messages: 0,
			Recent:   0,
			Series:   hSeries,
		}
		a.humMap[*mr.aID] = entry
		a.humOrder = append(a.humOrder, *mr.aID)
	}
	entry.Messages++
	if isRecent {
		entry.Recent++
	}
	entry.Series[idx]++
}

// buildOverviewThreadEntry assembles one `window.threads` line from the accumulated stats
// and the batch data.
func (rt *Router) buildOverviewThreadEntry(ot overviewThreadRow, acc *overviewThreadAcc, batch overviewThreadBatch, ovTeamTags map[int64][]string, allHPPresence map[int64]*uiUserPresence, sharedThreadsByTeam map[int64][]overviewSharedThreadSummary) uiOverviewThread {
	thSessions := threadSessionLines(acc, batch.sessMembersByThread[ot.id])
	thHumans := threadHumanEntries(acc.humOrder, acc.humMap, batch.humanMembersByThread[ot.id])
	members := threadMemberCodes(acc, batch.sessMembersByThread[ot.id])
	humanMembers := threadHumanMemberRefs(acc, batch.humanMembersByThread[ot.id])
	humanParticipants := threadHumanParticipants(ot, acc, batch, allHPPresence)
	sharingVal := threadSharingLine(ot, acc, ovTeamTags, sharedThreadsByTeam)
	externalOut := threadExternalLines(acc)
	last3 := batch.last3ByThread[ot.id]
	if last3 == nil {
		last3 = make([]uiOverviewLast3, 0)
	}
	thMsgsTotal := batch.totalMsgsByThread[ot.id]
	if thMsgsTotal < acc.thMsgs {
		thMsgsTotal = acc.thMsgs
	}
	return uiOverviewThread{
		ID:                ot.id,
		Subject:           ot.subj,
		State:             ot.state,
		TeamID:            ot.teamID,
		Members:           members,
		HumanMembers:      humanMembers,
		HumanParticipants: humanParticipants,
		Type:              ot.thType,
		LastActivityAt:    ot.lastAct.UTC().Format(time.RFC3339Nano),
		Sharing:           sharingVal,
		External:          externalOut,
		Messages:          acc.thMsgs,
		MessagesTotal:     thMsgsTotal,
		Recent:            acc.thRecent,
		NextWakeup:        batch.wakeupsByThread[ot.id],
		Sessions:          thSessions,
		Humans:            thHumans,
		Guests:            batch.guestsCntByThread[ot.id],
		Series:            acc.thSeries,
		RecentSeries:      acc.recentSeries,
		Last3:             last3,
	}
}

// threadSessionLines builds `threads[].sessions`: the current live session participants
// (folded to handoff chain heads) flag the member lines.
func threadSessionLines(acc *overviewThreadAcc, participants []string) []uiOverviewThreadSession {
	currentMembers := make(map[string]struct{}, len(participants))
	for _, sc := range participants {
		currentMembers[acc.resolveChainCode(sc)] = struct{}{}
	}
	thSessions := make([]uiOverviewThreadSession, 0, len(acc.sessOrder))
	for _, sc := range acc.sessOrder {
		_, isMember := currentMembers[sc]
		thSessions = append(thSessions, uiOverviewThreadSession{
			Code:     sc,
			Messages: acc.sessMap[sc],
			Recent:   acc.sessRecentMap[sc],
			Series:   acc.sessSeries[sc],
			Member:   isMember,
		})
	}
	return thSessions
}

// threadMemberCodes lists the passive member session codes (participating but 0 messages in
// the window).
func threadMemberCodes(acc *overviewThreadAcc, participants []string) []string {
	members := make([]string, 0)
	seenMemberCode := make(map[string]struct{})
	for _, sc := range participants {
		fc := acc.resolveChainCode(sc)
		if _, spoke := acc.sessMap[fc]; !spoke {
			if _, dup := seenMemberCode[fc]; !dup {
				seenMemberCode[fc] = struct{}{}
				members = append(members, fc)
			}
		}
	}
	return members
}

// threadHumanMemberRefs lists the passive human member objects (participating but 0 messages
// in the window).
func threadHumanMemberRefs(acc *overviewThreadAcc, humanMembers []humanMemberRow) []uiOverviewHumanMemberRef {
	out := make([]uiOverviewHumanMemberRef, 0)
	for _, hm := range humanMembers {
		if _, spoke := acc.humMap[hm.agentID]; !spoke {
			out = append(out, uiOverviewHumanMemberRef{
				AgentID: hm.agentID,
				Handle:  hm.handle,
			})
		}
	}
	return out
}

// threadHumanParticipants builds `threads[].human_participants` (teammates included):
// everyone who joined the thread or wrote in it during the window, keyed by user, even
// without any agent.
func threadHumanParticipants(ot overviewThreadRow, acc *overviewThreadAcc, batch overviewThreadBatch, allHPPresence map[int64]*uiUserPresence) []uiOverviewHumanParticipant {
	humanParticipants := make([]uiOverviewHumanParticipant, 0)
	hpSeen := make(map[int64]int)
	addHumanParticipant := func(uid int64, name string, msgs int) {
		if uid <= 0 {
			return
		}
		if idx, ok := hpSeen[uid]; ok {
			humanParticipants[idx].Messages += msgs
			return
		}
		hpSeen[uid] = len(humanParticipants)
		humanParticipants = append(humanParticipants, uiOverviewHumanParticipant{
			UserID:      uid,
			AgentType:   "human",
			DisplayName: name,
			IsMe:        uid == acc.userID,
			Messages:    msgs,
		})
	}
	for _, hm := range batch.humanMembersByThread[ot.id] {
		addHumanParticipant(hm.userID, hm.displayName, 0)
	}
	for _, mr := range batch.thMsgsByID[ot.id] {
		if mr.aID != nil && isHumanAgentType(mr.aType) {
			addHumanParticipant(mr.ownerUserID, mr.ownerDisplayName, 1)
		}
	}
	for i := range humanParticipants {
		humanParticipants[i].Presence = allHPPresence[humanParticipants[i].UserID]
	}
	return humanParticipants
}

// threadSharingLine builds the `sharing` block of a team thread and registers the thread as
// shared with its team.
func threadSharingLine(ot overviewThreadRow, acc *overviewThreadAcc, ovTeamTags map[int64][]string, sharedThreadsByTeam map[int64][]overviewSharedThreadSummary) *uiOverviewThreadSharing {
	if !acc.isTeamThread {
		return nil
	}
	sharedThreadsByTeam[*ot.teamID] = append(sharedThreadsByTeam[*ot.teamID], overviewSharedThreadSummary{
		id:         ot.id,
		subject:    ot.subj,
		visibility: ot.teamVisibility,
		state:      ot.state,
	})
	return &uiOverviewThreadSharing{
		Team: uiOverviewTeamRef{
			ID:           *ot.teamID,
			Name:         ot.teamName,
			Organization: ot.orgName,
			ContextTags:  nonNilContextTags(ovTeamTags[*ot.teamID]),
		},
		Visibility: ot.teamVisibility,
	}
}

// threadExternalLines builds `threads[].external`, most active foreign author first.
func threadExternalLines(acc *overviewThreadAcc) []uiOverviewExternal {
	extList := make([]*overviewExtAuthor, 0, len(acc.extAuthors))
	for _, ea := range acc.extAuthors {
		extList = append(extList, ea)
	}
	sort.Slice(extList, func(i, j int) bool {
		if extList[i].messages != extList[j].messages {
			return extList[i].messages > extList[j].messages
		}
		return extList[i].name < extList[j].name
	})
	externalOut := make([]uiOverviewExternal, 0, len(extList))
	for _, ea := range extList {
		extEntry := uiOverviewExternal{
			Name:     ea.name,
			Owner:    ea.owner,
			Human:    ea.human,
			Messages: ea.messages,
		}
		if !ea.human && ea.agentType != "" {
			extEntry.AgentType = formatAgentTypeV3(ea.agentType)
		}
		if ea.publicNameSource != "" {
			extEntry.PublicNameSource = ea.publicNameSource
		}
		externalOut = append(externalOut, extEntry)
	}
	return externalOut
}
