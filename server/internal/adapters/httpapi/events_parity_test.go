package httpapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func TestNormalizeSystemEventDocumentEnglishAndFrench(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		event     string
		raw       any
		content   string
		causedBy  string
		wantEvent string
		wantQui   string
		wantTitre string
		check     func(t *testing.T, d map[string]any)
	}{
		{
			name:      "english deposited without event_data",
			event:     "document",
			content:   `Document "Architecture notes" deposited by api-core-gemini@host-a`,
			wantEvent: "document",
			wantQui:   "api-core-gemini@host-a",
			wantTitre: "Architecture notes",
		},
		{
			name:      "english deposited by guest without event_data",
			event:     "document",
			content:   `Document "External review" deposited by guest reviewer-1`,
			wantEvent: "document",
			wantQui:   "reviewer-1",
			wantTitre: "External review",
		},
		{
			name:      "english updated version without event_data",
			event:     "document",
			content:   `api-core-gemini@host-a updated "Architecture notes" (v2)`,
			wantEvent: "document",
			wantQui:   "api-core-gemini@host-a",
			wantTitre: "Architecture notes",
			check: func(t *testing.T, d map[string]any) {
				if d["version"] != 2 {
					t.Fatalf("expected version 2, got %#v", d["version"])
				}
			},
		},
		{
			name:      "english added files without event_data",
			event:     "document",
			content:   `api-core-gemini@host-a added 3 files to "Review deck"`,
			wantEvent: "document",
			wantQui:   "api-core-gemini@host-a",
			wantTitre: "Review deck",
			check: func(t *testing.T, d map[string]any) {
				if d["fichiers"] != 3 {
					t.Fatalf("expected fichiers=3, got %#v", d["fichiers"])
				}
			},
		},
		{
			name:      "english deck opened without event_data",
			event:     "document",
			content:   `Deck "Sprint review" opened by api-core-gemini@host-a`,
			wantEvent: "document",
			wantQui:   "api-core-gemini@host-a",
			wantTitre: "Sprint review",
			check: func(t *testing.T, d map[string]any) {
				if d["travail"] != true {
					t.Fatalf("expected travail=true, got %#v", d["travail"])
				}
			},
		},
		{
			name:      "english finished archived restored pinned unpinned deleted feedback",
			event:     "document",
			content:   `operator-a@agora sent feedback on "Sprint review" (2 kept, 1 rejected) — odea deck read 1 2`,
			wantEvent: "document",
			wantQui:   "operator-a@agora",
			wantTitre: "Sprint review",
			check: func(t *testing.T, d map[string]any) {
				if d["retours"] != true {
					t.Fatalf("expected retours=true, got %#v", d["retours"])
				}
				if d["resume"] != "2 kept, 1 rejected" {
					t.Fatalf("expected resume, got %#v", d["resume"])
				}
			},
		},
		{
			name:      "legacy french deposited without event_data",
			event:     "document",
			content:   `Document « Plan de migration » déposé par api-core-claude@host-a`,
			wantEvent: "document",
			wantQui:   "api-core-claude@host-a",
			wantTitre: "Plan de migration",
		},
		{
			name:      "legacy french updated without event_data",
			event:     "document",
			content:   `api-core-claude@host-a a mis à jour « Plan de migration » (v4)`,
			wantEvent: "document",
			wantQui:   "api-core-claude@host-a",
			wantTitre: "Plan de migration",
			check: func(t *testing.T, d map[string]any) {
				if d["version"] != 4 {
					t.Fatalf("expected version 4, got %#v", d["version"])
				}
			},
		},
		{
			name:      "legacy french added files without event_data",
			event:     "document",
			content:   `api-core-claude@host-a a ajouté 2 fichiers à « Revue UX »`,
			wantEvent: "document",
			wantQui:   "api-core-claude@host-a",
			wantTitre: "Revue UX",
			check: func(t *testing.T, d map[string]any) {
				if d["fichiers"] != 2 {
					t.Fatalf("expected fichiers=2, got %#v", d["fichiers"])
				}
			},
		},
		{
			name:      "existing french event_data preserved",
			event:     "document",
			raw:       map[string]any{"qui": "api-core-claude@host-a", "titre": "Spec", "travail": true},
			content:   "ignored",
			wantEvent: "document",
			wantQui:   "api-core-claude@host-a",
			wantTitre: "Spec",
			check: func(t *testing.T, d map[string]any) {
				if d["travail"] != true {
					t.Fatalf("expected travail=true, got %#v", d["travail"])
				}
			},
		},
		{
			name:      "unparseable document falls back cleanly to empty event",
			event:     "document",
			content:   "Some unstructured document notice",
			wantEvent: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev, data := normalizeSystemEvent(tc.event, tc.raw, tc.content, tc.causedBy)
			if ev != tc.wantEvent {
				t.Fatalf("event = %q, want %q (data=%#v)", ev, tc.wantEvent, data)
			}
			if tc.wantEvent == "" {
				if data != nil {
					t.Fatalf("expected nil data on fallback, got %#v", data)
				}
				return
			}
			if data["qui"] != tc.wantQui {
				t.Fatalf("qui = %#v, want %q", data["qui"], tc.wantQui)
			}
			if data["titre"] != tc.wantTitre {
				t.Fatalf("titre = %#v, want %q", data["titre"], tc.wantTitre)
			}
			if tc.check != nil {
				tc.check(t, data)
			}
		})
	}
}

func TestNormalizeSystemEventLifecycleAndParticipants(t *testing.T) {
	t.Parallel()

	t.Run("opened uses causedByHandle when content omits actor", func(t *testing.T) {
		ev, d := normalizeSystemEvent("opened", nil, "Thread opened: Weekly sync", "api-core-gemini@host-a")
		if ev != "opened" || d["qui"] != "api-core-gemini@host-a" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}
	})

	t.Run("goal maps english keys from UI actions", func(t *testing.T) {
		ev, d := normalizeSystemEvent("goal", map[string]any{"goal": "Ship parity"}, "Thread goal set: Ship parity", "operator@agora")
		if ev != "goal" || d["qui"] != "operator@agora" || d["but"] != "Ship parity" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}
	})

	t.Run("renamed maps english old/new keys and rejects access change", func(t *testing.T) {
		ev, d := normalizeSystemEvent("renamed", map[string]any{"old": "Old", "new": "New"}, `Thread renamed to "New" by operator.`, "operator@agora")
		if ev != "renamed" || d["qui"] != "operator@agora" || d["ancien"] != "Old" || d["nouveau"] != "New" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}

		// Access changes are not handled by the client's renamed template, so fall back to raw content.
		ev2, d2 := normalizeSystemEvent("renamed", map[string]any{"qui": "operator@agora", "acces": "libre"}, "operator@agora set the thread to open-access", "")
		if ev2 != "" || d2 != nil {
			t.Fatalf("expected fallback for acces rename, got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("reopened maps reason to motif", func(t *testing.T) {
		ev, d := normalizeSystemEvent("reopened", map[string]any{"reason": "Need follow-up"}, "Thread reopened: Need follow-up", "operator@agora")
		if ev != "reopened" || d["qui"] != "operator@agora" || d["motif"] != "Need follow-up" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}

		// Without a reason/motif, fall back cleanly so client does not render undefined.
		ev2, d2 := normalizeSystemEvent("reopened", nil, "Thread reopened.", "operator@agora")
		if ev2 != "" || d2 != nil {
			t.Fatalf("expected fallback when motif missing, got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("left wraps qui as object with nom", func(t *testing.T) {
		ev, d := normalizeSystemEvent("left", nil, "api-core-gemini@host-a left the thread — reason: done", "")
		if ev != "left" {
			t.Fatalf("expected left, got %q", ev)
		}
		qm, ok := d["qui"].(map[string]any)
		if !ok || qm["nom"] != "api-core-gemini@host-a" {
			t.Fatalf("expected qui={nom:...}, got %#v", d["qui"])
		}
		if d["raison"] != "done" {
			t.Fatalf("expected raison=done, got %#v", d["raison"])
		}
	})

	t.Run("invited parses Go messaging service join line with causedByHandle", func(t *testing.T) {
		ev, d := normalizeSystemEvent("invited", nil, "worker-claude@host-b joined the thread.", "api-core-gemini@host-a")
		if ev != "invited" || d["invite"] != "worker-claude@host-b" || d["qui"] != "api-core-gemini@host-a" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}
	})

	t.Run("removed handles Go format and worker availability expiry", func(t *testing.T) {
		ev, d := normalizeSystemEvent("removed", nil, "api-core-gemini@host-a removed worker-claude@host-b from the thread.", "")
		if ev != "removed" || d["qui"] != "api-core-gemini@host-a" || d["retire"] != "worker-claude@host-b" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}

		ev2, d2 := normalizeSystemEvent("removed", map[string]any{
			"by":      "availability",
			"removed": "worker-claude@host-b",
			"team":    "core",
			"owner":   "operator",
		}, "worker-claude@host-b is no longer available to team core (availability expired).", "")
		if ev2 != "removed" || d2["par"] != "disposition" || d2["retire"] != "worker-claude@host-b" || d2["equipe"] != "core" {
			t.Fatalf("got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("gateway worker events map to passerelle fields", func(t *testing.T) {
		ev, d := normalizeSystemEvent("removed", map[string]any{
			"by":           "gateway",
			"who":          "guest-1",
			"stage":        "expired",
			"never_joined": true,
		}, `Guest gateway "guest-1" expired before the guest joined.`, "")
		if ev != "removed" || d["par"] != "passerelle" || d["etape"] != "expiree" || d["qui"] != "guest-1" || d["jamais_entre"] != true {
			t.Fatalf("got (%q, %#v)", ev, d)
		}

		ev2, d2 := normalizeSystemEvent("invited", map[string]any{
			"by":    "gateway",
			"who":   "guest-1",
			"stage": "soon",
		}, `Guest gateway "guest-1" expires in 15 min.`, "")
		if ev2 != "invited" || d2["par"] != "passerelle" || d2["etape"] != "bientot" || d2["dans"] != "15 min" {
			t.Fatalf("got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("wake, block_status, question_closed, request_withdrawn, launch_failed", func(t *testing.T) {
		ev, d := normalizeSystemEvent("wake", map[string]any{"what": "occurrence", "n": 2, "text": "Check status", "who": "operator@agora"}, "Wake-up #2 (set by operator@agora): Check status", "")
		if ev != "wake" || d["n"] != 2 || d["texte"] != "Check status" {
			t.Fatalf("wake occurrence got (%q, %#v)", ev, d)
		}

		evW, dW := normalizeSystemEvent("wake", nil, "Wakeup #3 withdrawn.", "operator@agora")
		if evW != "wake" || dW["quoi"] != "arret" || dW["n"] != 3 || dW["raison"] != "withdrawn" {
			t.Fatalf("wake withdrawn got (%q, %#v)", evW, dW)
		}

		evB, dB := normalizeSystemEvent("block_status", nil, `operator@agora marked "Intro paragraph": Kept (block 1 of "Spec")`, "")
		if evB != "block_status" || dB["qui"] != "operator@agora" || dB["extrait"] != "Intro paragraph" || dB["libelle"] != "Kept" {
			t.Fatalf("block_status got (%q, %#v)", evB, dB)
		}

		evQ, dQ := normalizeSystemEvent("question_closed", map[string]any{"request_id": 42}, "Question #42 closed by operator@agora: obsolete", "")
		if evQ != "question_closed" || dQ["qui"] != "operator@agora" || dQ["demande"] != 42 {
			t.Fatalf("question_closed got (%q, %#v)", evQ, dQ)
		}

		evR, dR := normalizeSystemEvent("request_withdrawn", nil, "api-core-gemini@host-a withdrew request #99 — reason: superseded", "")
		if evR != "request_withdrawn" || dR["qui"] != "api-core-gemini@host-a" || dR["demande"] != int64(99) || dR["raison"] != "superseded" {
			t.Fatalf("request_withdrawn got (%q, %#v)", evR, dR)
		}

		evL, dL := normalizeSystemEvent("launch_failed", map[string]any{"action": 7, "reason": "timeout", "machine": "host-a"}, "Spawn #7 failed on host-a: timeout.", "")
		if evL != "launch_failed" || dL["raison"] != "timeout" || dL["machine"] != "host-a" {
			t.Fatalf("launch_failed got (%q, %#v)", evL, dL)
		}
	})
}

func TestBuildMessagesPageJSONSystemEventParity(t *testing.T) {
	t.Parallel()

	rt := &Router{}
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	page := app.MessagePage{
		Items: []domain.Message{
			{
				ID:        1,
				ThreadID:  10,
				Kind:      domain.MessageKindSystem,
				Content:   `Document "Parity Report" deposited by api-core-gemini@host-a`,
				Event:     "document",
				CreatedAt: now,
			},
			{
				ID:        2,
				ThreadID:  10,
				Kind:      domain.MessageKindSystem,
				Content:   "Unstructured document line",
				Event:     "document",
				CreatedAt: now,
			},
			{
				ID:        3,
				ThreadID:  10,
				Kind:      domain.MessageKindSystem,
				Content:   "api-core-gemini@host-a left the thread.",
				Event:     "left",
				CreatedAt: now,
			},
		},
		Total: 3,
	}

	raw, err := json.Marshal(rt.buildMessagesPageJSON(context.Background(), domain.Actor{Kind: domain.ActorOperator, UserID: 1}, 10, page))
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	items := resp.Items
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %#v", items)
	}

	// Item 0: parsed document event with structured qui + titre.
	if items[0]["event"] != "document" {
		t.Fatalf("item[0].event = %#v, want document", items[0]["event"])
	}
	ed0, ok := items[0]["event_data"].(map[string]any)
	if !ok || ed0["qui"] != "api-core-gemini@host-a" || ed0["titre"] != "Parity Report" {
		t.Fatalf("item[0].event_data = %#v", items[0]["event_data"])
	}

	// Item 1: unparseable document event omits event and event_data for safe raw content fallback.
	if _, hasEvent := items[1]["event"]; hasEvent {
		t.Fatalf("item[1] should omit event on fallback, got %#v", items[1]["event"])
	}
	if _, hasData := items[1]["event_data"]; hasData {
		t.Fatalf("item[1] should omit event_data on fallback, got %#v", items[1]["event_data"])
	}

	// Item 2: left event carries qui as {nom: ...}.
	if items[2]["event"] != "left" {
		t.Fatalf("item[2].event = %#v, want left", items[2]["event"])
	}
	ed2, ok := items[2]["event_data"].(map[string]any)
	if !ok {
		t.Fatalf("item[2].event_data = %#v", items[2]["event_data"])
	}
	qm, ok := ed2["qui"].(map[string]any)
	if !ok || qm["nom"] != "api-core-gemini@host-a" {
		t.Fatalf("item[2].event_data.qui = %#v", ed2["qui"])
	}
}

func TestNormalizeSystemEventLegacyFallbacksWithoutRegex(t *testing.T) {
	t.Parallel()

	t.Run("closed by with conclusion and creator marker", func(t *testing.T) {
		ev, d := normalizeSystemEvent("closed", nil, "Thread closed by operator@agora. Conclusion: shipped", "")
		if ev != "closed" || d["qui"] != "operator@agora" || d["conclusion"] != "shipped" {
			t.Fatalf("got (%q, %#v)", ev, d)
		}
		ev2, d2 := normalizeSystemEvent("fermeture", nil, "Fil fermé par chef@h, pas son créateur (absent). Conclusion : livré", "")
		if ev2 != "closed" || d2["qui"] != "chef@h" || d2["conclusion"] != "livré" {
			t.Fatalf("FR creator marker got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("closed cold extracts days in both languages", func(t *testing.T) {
		ev, d := normalizeSystemEvent("closed_cold", nil, "Thread closed after no message for 21 d (inactivity).", "")
		if ev != "closed_cold" || d["jours"] != 21 {
			t.Fatalf("EN got (%q, %#v)", ev, d)
		}
		ev2, d2 := normalizeSystemEvent("fermeture_froid", nil, "Fil fermé : aucun message depuis 14 j.", "")
		if ev2 != "closed_cold" || d2["jours"] != 14 {
			t.Fatalf("FR got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("renamed thread with arrow in both languages", func(t *testing.T) {
		ev, d := normalizeSystemEvent("renamed", nil, `Thread renamed by operator@agora: "Old" -> "New"`, "")
		if ev != "renamed" || d["ancien"] != "Old" || d["nouveau"] != "New" || d["qui"] != "operator@agora" {
			t.Fatalf("EN got (%q, %#v)", ev, d)
		}
		ev2, d2 := normalizeSystemEvent("renommage", nil, `Fil renommé par chef@h : « Ancien » → « Nouveau »`, "")
		if ev2 != "renamed" || d2["ancien"] != "Ancien" || d2["nouveau"] != "Nouveau" {
			t.Fatalf("FR got (%q, %#v)", ev2, d2)
		}
	})

	t.Run("launch family fallbacks", func(t *testing.T) {
		_, d := normalizeSystemEvent("launch", nil, `Spawn requested by operator@agora: action #4, role "dev"`, "")
		if d["qui"] != "operator@agora" || d["role"] != "dev" {
			t.Fatalf("launch got %#v", d)
		}
		_, d2 := normalizeSystemEvent("launch_done", nil, "Session spawned on host-b (claude)", "")
		if d2["machine"] != "host-b" {
			t.Fatalf("launch_done got %#v", d2)
		}
		_, d3 := normalizeSystemEvent("lancement_echec", nil, "Lancement #9 échoué sur host-c : quota épuisé.", "")
		if d3["machine"] != "host-c" || d3["raison"] != "quota épuisé" {
			t.Fatalf("launch_failed FR got %#v", d3)
		}
	})

	t.Run("end family fallbacks", func(t *testing.T) {
		_, d := normalizeSystemEvent("end_requested", nil, "Termination requested by operator@agora for session abcde (action #12)", "")
		if d["qui"] != "operator@agora" || d["session"] != "abcde" {
			t.Fatalf("end_requested got %#v", d)
		}
		_, d2 := normalizeSystemEvent("end_failed", nil, "Termination of session abcde failed: busy (action #13)", "")
		if d2["session"] != "abcde" || d2["raison"] != "busy" {
			t.Fatalf("end_failed got %#v", d2)
		}
	})

	t.Run("mandate and wake fallbacks", func(t *testing.T) {
		_, d := normalizeSystemEvent("mandat", nil, "Mandat : cheffe@h parle désormais pour l'équipe", "")
		if d["qui"] != "cheffe@h" {
			t.Fatalf("mandate got %#v", d)
		}
		_, d2 := normalizeSystemEvent("wake", nil, "⏰ Wake-up #5 set by operator@agora: Vérifier la CI — chaque heure", "")
		if d2["n"] != 5 || d2["quoi"] != "pose" || d2["texte"] != "Vérifier la CI" || d2["cadence"] != "chaque heure" {
			t.Fatalf("wake set got %#v", d2)
		}
		_, d3 := normalizeSystemEvent("wake", nil, "Wakeup #6 stopped (obsolete).", "")
		if d3["quoi"] != "arret" || d3["raison"] != "obsolete" {
			t.Fatalf("wake stop got %#v", d3)
		}
	})

	t.Run("block remark and document remark fallbacks", func(t *testing.T) {
		_, d := normalizeSystemEvent("block_remark", nil, `operator@agora wrote a remark on "Intro" (block 2 of "Spec")`, "")
		if d["qui"] != "operator@agora" || d["extrait"] != "Intro" || d["bloc"] != 2 || d["titre"] != "Spec" {
			t.Fatalf("block_remark got %#v", d)
		}
		_, d2 := normalizeSystemEvent("document_remarque", nil, `chef@h a écrit une remarque sur « Plan »`, "")
		if d2["qui"] != "chef@h" || d2["titre"] != "Plan" {
			t.Fatalf("document_remark got %#v", d2)
		}
	})

	t.Run("structured event_data wins over prose", func(t *testing.T) {
		_, d := normalizeSystemEvent("closed", map[string]any{"qui": "structured@h", "conclusion": "real"},
			"Thread closed by prose@agora. Conclusion: prose", "")
		if d["qui"] != "structured@h" || d["conclusion"] != "real" {
			t.Fatalf("structured priority got %#v", d)
		}
	})
}
