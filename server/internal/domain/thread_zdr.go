package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// A thread brings together sessions of several projects. When one of them works for a
// client under zero data retention (data_marks.go) and another runs on a subscription
// that is not ZDR, Agora says so in the thread: a signal, never a refusal.

// ThreadSession is an open session in a thread, owned by the thread's owner.
type ThreadSession struct {
	ThreadID  int64
	SessionID int64
	AgentID   int64
	MachineID int64
	Name      string // its role, else #code
	Tool      string
	Model     string
	ClientZDR bool // its project works for a client under ZDR
}

// ThreadZDR is what Agora knows of the sessions of one owner's threads.
type ThreadZDR struct {
	Sessions      []ThreadSession
	Installations []Installation
	Accounts      []ToolAccount
}

// ThreadZDRNotice is one line Agora writes in a thread about one subscription. Client
// says that a session working for the client itself runs on it.
type ThreadZDRNotice struct {
	ThreadID     int64
	Subscription string // provider, and the model when only the model is not ZDR
	Label        string
	Client       bool
	Sessions     []string // sessions of the client's project on it
}

// ThreadZDREvent marks the lines of this file: a system line carries it as "by" in its
// event data.
const ThreadZDREvent = "zdr"

// notZDR names the subscription of a session when it is not ZDR, "" otherwise or when
// its tool is unknown.
func (z ThreadZDR) notZDR(s ThreadSession) (subscription, label string) {
	if s.Tool == "" {
		return "", ""
	}
	var machine []Installation
	for _, inst := range z.Installations {
		if inst.MachineID == s.MachineID {
			machine = append(machine, inst)
		}
	}
	label = ToolDisplayName(NormalizeToolAlias(s.Tool))
	providers := toolProviders(s.Tool, machine, z.Accounts)
	for _, prov := range providers {
		if !providerZDR(prov, z.Accounts) {
			if prov == "" {
				prov = strings.ToLower(label)
			}
			return prov, label
		}
	}
	norm := NormalizeToolAlias(strings.TrimSpace(s.Tool))
	for _, inst := range machine {
		if strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) && modelNotZDR(inst.Capabilities, s.Model) {
			return providers[0] + ":" + s.Model, fmt.Sprintf("%s (%s)", label, s.Model)
		}
	}
	return "", ""
}

func (z ThreadZDR) inThread(threadID int64) (sessions []ThreadSession, client bool) {
	for _, s := range z.Sessions {
		if s.ThreadID == threadID {
			sessions = append(sessions, s)
			client = client || s.ClientZDR
		}
	}
	return sessions, client
}

// Notices returns the lines the threads call for, one per thread and subscription.
func (z ThreadZDR) Notices() []ThreadZDRNotice {
	var out []ThreadZDRNotice
	done := make(map[int64]bool)
	for _, first := range z.Sessions {
		if done[first.ThreadID] {
			continue
		}
		done[first.ThreadID] = true
		sessions, client := z.inThread(first.ThreadID)
		if !client {
			continue
		}
		at := make(map[string]int)
		for _, s := range sessions {
			subscription, label := z.notZDR(s)
			if subscription == "" {
				continue
			}
			i, ok := at[subscription]
			if !ok {
				i = len(out)
				at[subscription] = i
				out = append(out, ThreadZDRNotice{ThreadID: first.ThreadID, Subscription: subscription, Label: label})
			}
			if s.ClientZDR {
				out[i].Client = true
				out[i].Sessions = append(out[i].Sessions, s.Name)
			}
		}
	}
	return out
}

// Said reports whether a line already written in the thread makes this one needless.
func (n ThreadZDRNotice) Said(written []ThreadZDRNotice) bool {
	for _, w := range written {
		if w.ThreadID == n.ThreadID && w.Subscription == n.Subscription && (w.Client || !n.Client) {
			return true
		}
	}
	return false
}

// Line is the text agents read.
func (n ThreadZDRNotice) Line() string {
	if n.Client {
		return fmt.Sprintf("%s is not ZDR, and runs a session that works for a client under ZDR: %s. The owner decides.", n.Label, strings.Join(n.Sessions, ", "))
	}
	return fmt.Sprintf("%s is not ZDR: talk freely, without the client's confidential data.", n.Label)
}

// EventData is the event data of the line.
func (n ThreadZDRNotice) EventData() []byte {
	data := map[string]any{
		"by":           ThreadZDREvent,
		"subscription": n.Subscription,
		"label":        n.Label,
		"client":       n.Client,
	}
	if n.Client {
		data["sessions"] = n.Sessions
	}
	raw, _ := json.Marshal(data)
	return raw
}

// IsQuietSystemEvent reports a system line that reaches an agent with its next message,
// and wakes nobody by itself.
func IsQuietSystemEvent(event string, eventData []byte) bool {
	if event != "invited" || len(eventData) == 0 {
		return false
	}
	var data struct {
		By any `json:"by"`
	}
	return json.Unmarshal(eventData, &data) == nil && data.By == ThreadZDREvent
}

// WithoutLoneQuietItems holds back quiet lines while nothing else is to be delivered.
func WithoutLoneQuietItems(items []DeliveryItem) []DeliveryItem {
	for _, it := range items {
		if !it.Quiet {
			return items
		}
	}
	return []DeliveryItem{}
}

// ArrivalWarning tells whoever brings sessions into a thread what the thread line will
// say too late: a newcomer can read what is already written. arrives picks the sessions
// brought in; history says whether they read the past of the thread.
func (z ThreadZDR) ArrivalWarning(threadID int64, history bool, arrives func(ThreadSession) bool) string {
	sessions, client := z.inThread(threadID)
	if !client {
		return ""
	}
	for _, s := range sessions {
		_, label := z.notZDR(s)
		if !arrives(s) || s.ClientZDR || label == "" {
			continue
		}
		past := ""
		if history {
			past = " It can read what is already written there."
		}
		return fmt.Sprintf("%s is not ZDR, and thread #%d has a session working for a client under ZDR.%s Talk freely, without the client's confidential data.", label, threadID, past)
	}
	for _, s := range sessions {
		if !arrives(s) || !s.ClientZDR {
			continue
		}
		for _, other := range sessions {
			if _, label := z.notZDR(other); label != "" && !arrives(other) {
				return fmt.Sprintf("The session you bring in works for a client under ZDR, and thread #%d has %s in it, which is not ZDR. Talk freely, without the client's confidential data.", threadID, label)
			}
		}
	}
	return ""
}
