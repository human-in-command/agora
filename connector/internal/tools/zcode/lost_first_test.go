package zcode

// a first turn cut by a restart of the connector no longer freezes the
// conversation. Fake engine, fake machine: the live connector is never touched.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agora/connector/internal/machine"
)

// conversationFirst: a conversation read from disk in the middle of its first
// turn (FirstInFlight persisted, nothing watches it), its box open.
func conversationFirst(t *testing.T, z *ZCode, key string, pid int, start string) (*launchedConversation, string) {
	t.Helper()
	r := &launchedConversation{Job: "j_" + key, Key: key, Folder: "/w", Hold: true, LaunchedAt: 1,
		FirstInFlight: true, FirstPID: pid, FirstStart: start}
	z.launchedList[r.Job] = r
	unread, read := z.mailboxPaths(key)
	_ = os.MkdirAll(unread, 0o700)
	_ = os.MkdirAll(read, 0o700)
	return r, unread
}

func contentsOf(t *testing.T, dir string) string {
	t.Helper()
	var sb strings.Builder
	for _, f := range files(dir) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(b)
	}
	return sb.String()
}

// The observed case: the engine carrying the first turn is dead (never detached,
// died with the restart). At startup, the instruction kept on disk goes back into
// the box and the flag comes down.
func TestLostFirstDeadEngineRedeposits(t *testing.T) {
	z, _, _ := resumeBench(t)
	r, unread := conversationFirst(t, z, "sess_perdu", 4000000123, "d9") // no process with that name
	z.keepInstruction("sess_perdu", "CONSIGNE D'ACCUEIL : lis la vidéo")
	z.ResumeTurns()
	z.lmu.Lock()
	first := r.FirstInFlight
	z.lmu.Unlock()
	if first {
		t.Fatal("le premier tour perdu doit être baissé")
	}
	if c := contentsOf(t, unread); !strings.Contains(c, "CONSIGNE D'ACCUEIL : lis la vidéo") ||
		!strings.Contains(c, "Recovery") {
		t.Fatalf("la consigne gardée est redéposée dans la boîte : %q", c)
	}
	if _, err := os.Stat(z.instructionPath("sess_perdu")); !os.IsNotExist(err) {
		t.Fatalf("le fichier de consigne part avec la reprise : %v", err)
	}
	// persisted: another restart does not lower it again
	z2 := &ZCode{stateDir: z.stateDir, launchedList: map[string]*launchedConversation{}}
	z2.loadLaunched()
	if z2.launchedList[r.Job].FirstInFlight {
		t.Fatal("la baisse est persistée")
	}
}

// Without a kept instruction (a conversation spawned before this fix) and unknown
// identity: the database says "not in a turn" (here, absent), a resume message is
// dropped.
func TestLostFirstUnknownIdentityGenericMessage(t *testing.T) {
	z, _, _ := resumeBench(t)
	r, unread := conversationFirst(t, z, "sess_ancienne", 0, "")
	z.ResumeTurns()
	z.lmu.Lock()
	first := r.FirstInFlight
	z.lmu.Unlock()
	if first {
		t.Fatal("le premier tour perdu doit être baissé")
	}
	if c := contentsOf(t, unread); !strings.Contains(c, "Your first turn was interrupted") {
		t.Fatalf("message de reprise générique attendu : %q", c)
	}
}

// The engine carrying the first turn is still ALIVE (not re-adopted): never lowered
// on the mere absence of watcher — the flag stays, one log line says so, only once.
func TestLostFirstLiveEngineDoesNotDrop(t *testing.T) {
	z, mach, _ := resumeBench(t)
	var mu sync.Mutex
	var lines []string
	z.Journal = func(s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() }
	mach.process[4000000555] = "dX"
	r, unread := conversationFirst(t, z, "sess_vivant", 4000000555, "dX")
	z.keepInstruction("sess_vivant", "CONSIGNE")
	for i := 0; i < 3; i++ {
		if z.recoverLostFirst(r) {
			t.Fatal("moteur vivant : rien à reprendre")
		}
	}
	z.lmu.Lock()
	first := r.FirstInFlight
	z.lmu.Unlock()
	if !first || account(unread) != 0 {
		t.Fatalf("le drapeau reste et rien n'est déposé : premier=%v non lus=%d", first, account(unread))
	}
	if _, err := os.Stat(z.instructionPath("sess_vivant")); err != nil {
		t.Fatalf("la consigne reste gardée : %v", err)
	}
	mu.Lock()
	n := 0
	for _, l := range lines {
		if strings.Contains(l, "sess_vivant") && strings.Contains(l, "is still alive") {
			n++
		}
	}
	mu.Unlock()
	if n != 1 {
		t.Fatalf("une ligne au journal, une seule fois : %d", n)
	}
	// the engine dies: the next observation resumes the conversation
	delete(mach.process, 4000000555)
	if !z.recoverLostFirst(r) || account(unread) != 1 {
		t.Fatalf("moteur mort : reprise attendue (non lus=%d)", account(unread))
	}
}

// A first turn THIS process watches (started here, or re-adopted) is never touched,
// engine dead or not.
func TestLostFirstIgnoresFollowedTurn(t *testing.T) {
	z, _, _ := resumeBench(t)
	r, unread := conversationFirst(t, z, "sess_suivi", 4000000123, "d9")
	r.followedFirst = true
	if z.recoverLostFirst(r) || !r.FirstInFlight || account(unread) != 0 {
		t.Fatal("un tour suivi par ce processus reste tel quel")
	}
}

// End to end: the frozen conversation of the observed case starts again on its next
// wake-up — Agora's message and the instruction go through the resumed engine.
func TestLostFirstConversationRestarts(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	z.lmu.Lock()
	r.Hold, r.FirstInFlight = true, true // read from disk: nothing watches it
	z.lmu.Unlock()
	z.keepInstruction(r.Key, "CONSIGNE GARDÉE")
	depositMessage(t, l.unread, "Réponds juste : APRES-RELANCE")
	z.handleHold(r, l)
	if len(fake.sends) != 1 || !strings.Contains(fake.sends[0], "CONSIGNE GARDÉE") ||
		!strings.Contains(fake.sends[0], "APRES-RELANCE") {
		t.Fatalf("la conversation repart avec sa consigne et le message : %v", fake.sends)
	}
	z.lmu.Lock()
	first, holding := r.FirstInFlight, r.Hold
	z.lmu.Unlock()
	if first || !holding {
		t.Fatalf("premier=%v tenue=%v", first, holding)
	}
}

// The polling states the real state: no more "live engine" when there is none.
func TestPulseSaysRealState(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	z.lmu.Lock()
	r.Hold = true
	z.lmu.Unlock()
	_, why, _ := l.Pulse()
	if !strings.Contains(why, "without a live engine") {
		t.Fatalf("marquée tenue sans moteur : %q", why)
	}
	z.lmu.Lock()
	r.FirstInFlight = true
	z.lmu.Unlock()
	_, why, _ = l.Pulse()
	if !strings.Contains(why, "first turn unwatched") {
		t.Fatalf("premier tour gelé : %q", why)
	}
	z.lmu.Lock()
	r.FirstInFlight = false
	z.lmu.Unlock()
	if _, err := z.engineOf("/w"); err != nil {
		t.Fatal(err)
	}
	_, why, _ = l.Pulse()
	if !strings.Contains(why, "live engine") || strings.Contains(why, "without a live engine") {
		t.Fatalf("avec moteur : %q", why)
	}
}

// Each relay has its own scope name: an orphan left in an old scope no longer blocks
// the directory.
func TestRelayUnitUnique(t *testing.T) {
	a, b := relayUnit("/home/x/agora"), relayUnit("/home/x/agora")
	if a == b {
		t.Fatalf("deux lancements, deux noms : %s", a)
	}
	for _, n := range []string{a, b} {
		if !strings.HasPrefix(n, scopePrefix+shortHash("/home/x/agora")+"-") || n != machine.UnitName(n) {
			t.Fatalf("nom d'unité invalide : %s", n)
		}
	}
}

// The instruction file is kept at 0600, under a 0700 directory, and disappears.
func TestInstructionKeptAndForgotten(t *testing.T) {
	z, _, _ := resumeBench(t)
	z.keepInstruction("sess_c", "texte")
	p := z.instructionPath("sess_c")
	st, err := os.Stat(p)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("0600 attendu : %v %v", st, err)
	}
	if d, _ := os.Stat(filepath.Dir(p)); d == nil || d.Mode().Perm() != 0o700 {
		t.Fatalf("dossier 0700 attendu : %v", d)
	}
	z.forgetInstruction("sess_c")
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("la consigne s'oublie")
	}
}
