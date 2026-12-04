package zcode

// the exhausted GLM plan — FAKE engine, never the real binary. The plan is not a
// holding failure: no error pause, wake-ups wait for the resume time.

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
)

// planError: the real standard error of the 429 (form recorded in the machine's
// .err files), resume announced at `reprise` (China time).
func planError(resumed time.Time) string {
	r := resumed.In(chinaZone).Format("2006-01-02 15:04:05")
	return fmt.Sprintf(`ZCode Built-in skipped (not-due)
ProviderBusinessError: [1308][Usage limit reached for 5 hour. Your limit will reset at %s][202610052234281a]
  code: 'PROVIDER_BUSINESS_ERROR',
  providerCode: '1308',
  providerMessage: '[1308][Usage limit reached for 5 hour. Your limit will reset at %s][202610052234281a]',
  responseHeaders: {
    'retry-after': '1999',
    'set-cookie': 'acw_tc=ac12811b17911308694792084e0af3d4;path=/;HttpOnly;Max-Age=1800',
    'x-process-time': '1.171308',
  },
  responseStatus: 429,
}
Error: Turn execution failed (traceId: 4f15f59e)
`, r, r)
}

func TestPlanResume(t *testing.T) {
	now := time.Date(2026, 10, 5, 18, 1, 9, 0, time.UTC)
	// the announced time, in UTC+8: 02:34:28 on the 06th = 18:34:28 UTC on the 05th
	raw := planError(time.Date(2026, 10, 5, 18, 34, 28, 0, time.UTC))
	r, ok := PlanResume(raw, now)
	if !ok || !r.Equal(time.Date(2026, 10, 5, 18, 34, 28, 0, time.UTC)) {
		t.Fatalf("1308 : %v %v", r, ok)
	}
	if !strings.Contains(raw, "2026-10-06 02:34:28") {
		t.Fatalf("la reprise annoncée est en heure de Chine : %s", raw)
	}
	// 1310 (week/month), real form
	r, ok = PlanResume("ProviderBusinessError: [1310][Weekly/Monthly Limit Exhausted. Your limit will reset at 2026-10-07 16:32:36][x]", now)
	if !ok || !r.Equal(time.Date(2026, 10, 7, 8, 32, 36, 0, time.UTC)) {
		t.Fatalf("1310 : %v %v", r, ok)
	}
	// without an announced time: retry-after
	r, ok = PlanResume("providerCode: '1308',\n 'retry-after': '1999',", now)
	if !ok || r.Sub(now) != 1999*time.Second {
		t.Fatalf("retry-after : %v %v", r, ok)
	}
	// neither one nor the other: the default pause
	r, ok = PlanResume(`{"error":{"code":"1308"}}`, now)
	if !ok || r.Sub(now) != defaultPlanPause {
		t.Fatalf("défaut : %v %v", r, ok)
	}
	// negative proofs: a stale error (time passed), and "1308" occurrences that are not
	// a business code (cookie, processing time)
	if _, ok := PlanResume(planError(now.Add(-time.Minute)), now); ok {
		t.Fatal("une reprise déjà passée n'est pas un forfait épuisé")
	}
	if _, ok := PlanResume("'x-process-time': '1.171308',\n'set-cookie': 'acw_tc=ac12811b17911308694;'\nresponseStatus: 500", now); ok {
		t.Fatal("un 1308 hors code d'affaires n'est pas un forfait")
	}
	if _, ok := PlanResume("Error: Turn execution failed", now); ok {
		t.Fatal("une erreur ordinaire n'est pas un forfait")
	}
}

func TestNewFrom(t *testing.T) {
	if got := newFrom("ancien\n", "ancien\nneuf"); got != "neuf" {
		t.Fatalf("préfixe : %q", got)
	}
	before := strings.Repeat("abcdefghij", 60) + "FIN"
	after := before[100:] + "neuf" // the buffer has slid
	if got := newFrom(before, after); got != "neuf" {
		t.Fatalf("glissé : %q", got)
	}
}

type testJournal struct {
	mu    sync.Mutex
	lines []string
}

func (j *testJournal) write(s string) { j.mu.Lock(); j.lines = append(j.lines, s); j.mu.Unlock() }
func (j *testJournal) with(pattern string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, l := range j.lines {
		if strings.Contains(l, pattern) {
			n++
		}
	}
	return n
}

// Positive proof (holding): a plan 429 → a single attempt, none before the time,
// neither holding failure nor loss; after the resume, the message goes out.
func TestPlanHoldSingleAttempt(t *testing.T) {
	fake := newFakeEngine()
	resumed := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	fake.turnFailure = planError(resumed)
	z, l, r := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write
	depositMessage(t, l.unread, "Réponds juste : FORFAIT")
	for i := 0; i < 5; i++ {
		z.drive(l)
	}
	if n := fake.howMany("session/send"); n != 1 {
		t.Fatalf("un seul essai avant la reprise : %d", n)
	}
	if !z.planUntil.Equal(resumed) {
		t.Fatalf("reprise : %v, attendu %v", z.planUntil, resumed)
	}
	if !r.Hold || fake.a("session/close") || !z.planUntil.Equal(resumed) {
		t.Fatalf("le forfait n'est pas un échec de tenue : tenue=%v close=%v reprise=%v",
			r.Hold, fake.a("session/close"), z.planUntil)
	}
	if account(l.unread) != 1 {
		t.Fatal("le message reste dans la boîte")
	}
	if n := j.with("GLM plan exhausted, resuming at "); n != 1 {
		t.Fatalf("le journal le dit une fois : %d (%v)", n, j.lines)
	}
	// The plan is common to the account: another conversation waits too.
	r2 := &launchedConversation{Job: "j2", Key: "sess_autre", Folder: "/w"}
	z.launchedList[r2.Job] = r2
	z.drive(&zcodeDelivery{tool: z, key: r2.Key, unread: l.unread, read: l.read, tmp: l.tmp})
	if n := fake.howMany("session/send"); n != 1 {
		t.Fatalf("une autre conversation est suspendue aussi : %d envois", n)
	}
	// The resume: the message goes out.
	fake.mu.Lock()
	fake.turnFailure = ""
	fake.mu.Unlock()
	z.lmu.Lock()
	z.planUntil = time.Now().Add(-time.Second)
	z.lmu.Unlock()
	z.drive(l)
	if len(fake.sends) != 1 || account(l.unread) != 0 {
		t.Fatalf("après la reprise : %d envois réussis, %d non lus", len(fake.sends), account(l.unread))
	}
}

// Negative proof: an ordinary failure keeps the short 15 s pause and the
// conversation retries holding; no suspension.
func TestOrdinaryFailureKeepsShortPause(t *testing.T) {
	fake := newFakeEngine()
	fake.turnFailure = "Error: Turn execution failed (traceId: x)"
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : ORDINAIRE")
	before := time.Now()
	z.drive(l)
	if !z.planUntil.IsZero() {
		t.Fatal("un échec ordinaire ne suspend rien")
	}
	if r.Hold {
		t.Fatal("un échec ordinaire rend la conversation au prochain essai de tenue")
	}
	if p := r.nextTry.Sub(before); p < failurePause-time.Second || p > failurePause+time.Second {
		t.Fatalf("pause courte attendue (%s) : %s", failurePause, p)
	}
}

// Spawn during the exhausted plan: the conversation is born held, its instruction
// waits in the box (nothing sent, nothing lost).
func TestLaunchDuringPlanPause(t *testing.T) {
	fake := newFakeEngine()
	z, _, _ := holdBench(t, fake)
	z.planUntil = time.Now().Add(time.Hour)
	launched, err := z.Launch(contract.Launch{Folder: t.TempDir(), Instruction: "Accueil", Binary: "/x/zcode"})
	if err != nil || launched.SessionKey == "" {
		t.Fatalf("Lancer : %+v %v", launched, err)
	}
	if fake.a("session/send") {
		t.Fatal("aucun tour avant la reprise")
	}
	msgs := agoraMessages(z.mailboxes + "/" + launched.SessionKey + "/unread")
	if len(msgs) != 1 {
		t.Fatalf("la consigne attend dans la boîte : %d", len(msgs))
	}
	if text, taken := ResumeText(msgs); len(taken) != 1 || !strings.Contains(text, "Accueil") {
		t.Fatalf("consigne illisible : %q", text)
	}
}
