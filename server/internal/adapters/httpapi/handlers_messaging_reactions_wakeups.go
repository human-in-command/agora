package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

var reactionAliases = map[string]string{
	"d-accord":      "👍",
	"accord":        "👍",
	"agree":         "👍",
	"ok":            "👍",
	"j-adore":       "❤️",
	"adore":         "❤️",
	"coeur":         "❤️",
	"love":          "❤️",
	"bien-joue":     "🎉",
	"fete":          "🎉",
	"well-done":     "🎉",
	"bravo":         "👏",
	"merci":         "🙏",
	"thanks":        "🙏",
	"valide":        "✅",
	"approved":      "✅",
	"je-regarde":    "👀",
	"looking":       "👀",
	"vu":            "👀",
	"a-reflechir":   "🤔",
	"thinking":      "🤔",
	"vas-y":         "🚀",
	"go":            "🚀",
	"attention":     "⚠️",
	"warning":       "⚠️",
	"pas-convaincu": "😕",
	"unsure":        "😕",
	"pas-d-accord":  "👎",
	"disagree":      "👎",
	"mort-de-rire":  "😂",
	"mdr":           "😂",
	"plie-de-rire":  "🤣",
	"bisou":         "😘",
	"bisous":        "😘",
	"canon":         "🔥",
	"feu":           "🔥",
	"bluffant":      "🤯",
	"bonne-idee":    "💡",
	"100":           "💯",
}

func resolveReactionAlias(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return trimmed
	}
	key := strings.ToLower(trimmed)
	if mapped, ok := reactionAliases[key]; ok {
		return mapped
	}
	return trimmed
}

func (rt *Router) handlePutReaction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.AddReaction(r.Context(), actor, app.ReactionInput{
		ThreadID:  threadID,
		MessageID: messageID,
		Emoji:     resolveReactionAlias(r.PathValue("reaction")),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reactionResultToJSON(res))
}

func (rt *Router) handleDeleteReaction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.RemoveReaction(r.Context(), actor, app.ReactionInput{
		ThreadID:  threadID,
		MessageID: messageID,
		Emoji:     resolveReactionAlias(r.PathValue("reaction")),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reactionResultToJSON(res))
}

func (rt *Router) handlePostReaction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	messageID, err := parsePositiveID(r.PathValue("message_id"), "message_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Emoji    string `json:"emoji"`
		Reaction string `json:"reaction"`
		Action   string `json:"action"`
		Remove   bool   `json:"remove"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	emoji := strings.TrimSpace(body.Emoji)
	if emoji == "" {
		emoji = strings.TrimSpace(body.Reaction)
	}
	in := app.ReactionInput{
		ThreadID:  threadID,
		MessageID: messageID,
		Emoji:     emoji,
	}
	var res app.ReactionResult
	if body.Remove || strings.EqualFold(strings.TrimSpace(body.Action), "remove") {
		res, err = rt.deps.Messaging.RemoveReaction(r.Context(), actor, in)
	} else {
		res, err = rt.deps.Messaging.AddReaction(r.Context(), actor, in)
	}
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reactionResultToJSON(res))
}

func (rt *Router) handleCreateWakeup(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		In            string `json:"in"`
		To            string `json:"to"`
		At            string `json:"at"`
		Every         string `json:"every"`
		EveryInterval string `json:"every_interval"`
		Until         string `json:"until"`
		Times         *int   `json:"times"`
		Body          string `json:"body"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.CreateWakeup(r.Context(), actor, app.CreateWakeupInput{
		ThreadID:      threadID,
		Body:          body.Body,
		In:            body.In,
		To:            body.To,
		At:            body.At,
		Every:         body.Every,
		EveryInterval: body.EveryInterval,
		Until:         body.Until,
		Times:         body.Times,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	wJSON := wakeupToJSON(res.Wakeup, rt.deps.Clock.Now().UTC(), rt.deps.Location)
	line := fmt.Sprintf("wake-up %d set in thread %d: %s", res.Wakeup.Number, res.Wakeup.ThreadID, wJSON.Cadence)
	WriteJSON(w, http.StatusCreated, createWakeupPayload{
		Wakeup:          wJSON,
		SystemMessageID: res.SystemMessageID,
		Line:            line,
	})
}

func (rt *Router) handleListWakeups(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeAll := r.URL.Query().Get("all") == "true" || r.URL.Query().Get("all") == "1"
	list, err := rt.deps.Messaging.ListWakeups(r.Context(), actor, threadID, includeAll)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	items := make([]wakeupJSON, 0, len(list))
	for _, wk := range list {
		items = append(items, wakeupToJSON(wk, now, rt.deps.Location))
	}
	WriteJSON(w, http.StatusOK, listWakeupsPayload{
		ThreadID: threadID,
		Items:    items,
	})
}

func (rt *Router) handleDeleteWakeup(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	number, err := parsePositiveInt(r.PathValue("number"), "number")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Messaging.DeleteWakeup(r.Context(), actor, threadID, number)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deleteWakeupPayload{
		ThreadID:        res.ThreadID,
		Number:          res.Number,
		Removed:         true,
		SystemMessageID: res.SystemMessageID,
	})
}

type wakeupPresentation struct {
	NextLabel     any
	EndLabel      string
	FinishedLabel any
	MaxTimes      int
	Cadence       string
}

// formatWakeupClockLabel writes a wake-up date in the instance time zone: the time alone
// today, the day otherwise, with the year when it is not the current one.
func formatWakeupClockLabel(t, now time.Time, loc *time.Location) string {
	tl := t.In(loc)
	nl := now.In(loc)
	if tl.Year() == nl.Year() && tl.YearDay() == nl.YearDay() {
		return tl.Format("15:04")
	}
	if tl.Year() != nl.Year() {
		return tl.Format("02/01/2006 15:04")
	}
	return tl.Format("02/01 15:04")
}

// wakeupDaysLabel names the days of a recurring wake-up after "every".
func wakeupDaysLabel(set map[time.Weekday]bool) string {
	weekend := set[time.Saturday] && set[time.Sunday]
	switch {
	case len(set) == 7:
		return "day"
	case len(set) == 5 && !set[time.Saturday] && !set[time.Sunday]:
		return "weekday (Mon-Fri)"
	case len(set) == 2 && weekend:
		return "Sat and Sun"
	}
	var names []string
	for i := 1; i <= 7; i++ {
		if d := time.Weekday(i % 7); set[d] {
			names = append(names, d.String()[:3])
		}
	}
	return strings.Join(names, ", ")
}

func formatWakeupInterval(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	if seconds%86400 == 0 {
		d := seconds / 86400
		if d == 1 {
			return "1 day"
		}
		return fmt.Sprintf("%d days", d)
	}
	if seconds%3600 == 0 {
		h := seconds / 3600
		if h == 1 {
			return "1h"
		}
		return fmt.Sprintf("%dh", h)
	}
	if seconds%60 == 0 {
		m := seconds / 60
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%ds", seconds)
}

func parseWakeupWeekdaySet(days string) map[time.Weekday]bool {
	out := make(map[time.Weekday]bool)
	for _, tok := range strings.Split(strings.ToLower(days), ",") {
		switch strings.TrimSpace(tok) {
		case "1", "mon", "monday", "lun", "lundi":
			out[time.Monday] = true
		case "2", "tue", "tuesday", "mar", "mardi":
			out[time.Tuesday] = true
		case "3", "wed", "wednesday", "mer", "mercredi":
			out[time.Wednesday] = true
		case "4", "thu", "thursday", "jeu", "jeudi":
			out[time.Thursday] = true
		case "5", "fri", "friday", "ven", "vendredi":
			out[time.Friday] = true
		case "6", "sat", "saturday", "sam", "samedi":
			out[time.Saturday] = true
		case "7", "sun", "sunday", "dim", "dimanche":
			out[time.Sunday] = true
		}
	}
	return out
}

type optionalInt64 struct {
	Set   bool
	Value *int64
}

func (o *optionalInt64) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		o.Value = nil
		return nil
	}
	var v int64
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

func buildWakeupPresentation(now, firstAt, endsAt time.Time, intervalSec *int, days string, nextAt, finishedAt *time.Time, loc *time.Location) wakeupPresentation {
	loc = domain.LocationOrUTC(loc)
	var nextLabel any
	if nextAt != nil {
		nextLabel = formatWakeupClockLabel(*nextAt, now, loc)
	}
	endLabel := formatWakeupClockLabel(endsAt, now, loc)
	var finishedLabel any
	if finishedAt != nil {
		finishedLabel = formatWakeupClockLabel(*finishedAt, now, loc)
	}
	firstLabel := formatWakeupClockLabel(firstAt, now, loc)
	maxTimes := 1
	var cadence string

	daysTrim := strings.TrimSpace(days)
	switch {
	case intervalSec != nil && *intervalSec > 0:
		cadence, maxTimes = wakeupIntervalCadence(firstAt, endsAt, *intervalSec, firstLabel, endLabel)
	case daysTrim != "":
		cadence, maxTimes = wakeupDaysCadence(firstAt, endsAt, daysTrim, loc, endLabel)
	default:
		fl := firstAt.In(loc)
		nl := now.In(loc)
		if fl.Year() == nl.Year() && fl.YearDay() == nl.YearDay() {
			cadence = "once, at " + fl.Format("15:04")
		} else {
			cadence = "once, on " + firstLabel
		}
	}

	return wakeupPresentation{
		NextLabel:     nextLabel,
		EndLabel:      endLabel,
		FinishedLabel: finishedLabel,
		MaxTimes:      maxTimes,
		Cadence:       cadence,
	}
}

func wakeupIntervalCadence(firstAt, endsAt time.Time, intervalSec int, firstLabel, endLabel string) (string, int) {
	maxTimes := 1
	if endsAt.After(firstAt) {
		maxTimes = 1 + int(endsAt.Sub(firstAt).Seconds())/intervalSec
	}
	if maxTimes < 1 {
		maxTimes = 1
	}
	occ := "occurrence"
	if maxTimes > 1 {
		occ = "occurrences"
	}
	cadence := fmt.Sprintf("every %s, from %s to %s (at most %d %s)",
		formatWakeupInterval(intervalSec), firstLabel, endLabel, maxTimes, occ)
	return cadence, maxTimes
}

func wakeupDaysCadence(firstAt, endsAt time.Time, daysTrim string, loc *time.Location, endLabel string) (string, int) {
	maxTimes := 1
	wdSet := parseWakeupWeekdaySet(daysTrim)
	if len(wdSet) > 0 && !endsAt.Before(firstAt) {
		count := 0
		cur := firstAt.In(loc)
		endLoc := endsAt.In(loc)
		for !cur.After(endLoc) && count < 10000 {
			if wdSet[cur.Weekday()] {
				count++
			}
			cur = cur.AddDate(0, 0, 1)
		}
		if count > 0 {
			maxTimes = count
		}
	}
	occ := "occurrence"
	if maxTimes > 1 {
		occ = "occurrences"
	}
	cadence := fmt.Sprintf("every %s at %s, until %s (at most %d %s)",
		wakeupDaysLabel(wdSet), firstAt.In(loc).Format("15:04"), endLabel, maxTimes, occ)
	return cadence, maxTimes
}

func formatRequestStatusLine(recipient, state string, etaMin *int, result *string) string {
	line := recipient + ": " + state
	if etaMin != nil && *etaMin > 0 {
		line += fmt.Sprintf(" (ETA %dm)", *etaMin)
	}
	if result != nil && strings.TrimSpace(*result) != "" {
		line += " — " + strings.TrimSpace(*result)
	}
	return line
}

type wakeupJSON struct {
	ID              int64  `json:"id"`
	ThreadID        int64  `json:"thread_id"`
	Number          int    `json:"number"`
	Body            string `json:"body"`
	FirstFireAt     string `json:"first_fire_at"`
	FirstAtTime     string `json:"first_at_time"`
	IntervalSeconds *int   `json:"interval_seconds"`
	Days            any    `json:"days"`
	EndsAt          string `json:"ends_at"`
	NextFireAt      any    `json:"next_fire_at"`
	NextAt          any    `json:"next_at"`
	NextLabel       any    `json:"next_label"`
	FireCount       int    `json:"fire_count"`
	Times           int    `json:"times"`
	MaxTimes        int    `json:"max_times"`
	MaxFires        int    `json:"max_fires"`
	Cadence         string `json:"cadence"`
	EndLabel        string `json:"end_label"`
	FinishedLabel   any    `json:"finished_label"`
	LastFiredAt     any    `json:"last_fired_at"`
	LastAtTime      any    `json:"last_at_time"`
	SetBy           any    `json:"set_by"`
	SetAt           string `json:"set_at"`
	SetOn           string `json:"set_on"`
	State           string `json:"state"`
	EndReason       any    `json:"end_reason"`
	FinishedAt      any    `json:"finished_at"`
}

type createWakeupPayload struct {
	Wakeup          wakeupJSON `json:"wakeup"`
	SystemMessageID int64      `json:"system_message_id"`
	Line            string     `json:"line"`
}

type listWakeupsPayload struct {
	ThreadID int64        `json:"thread_id"`
	Items    []wakeupJSON `json:"items"`
}

type deleteWakeupPayload struct {
	ThreadID        int64 `json:"thread_id"`
	Number          int   `json:"number"`
	Removed         bool  `json:"removed"`
	SystemMessageID int64 `json:"system_message_id"`
}
