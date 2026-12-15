package update

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		r    int
	}{
		{"0.1.36", "0.1.39", -1},
		{"0.1.39", "0.1.36", 1},
		{"0.1.39", "0.1.39", 0},
		{"0.1.9", "0.1.10", -1}, // numeric, not lexical
		{"0.2.0", "0.1.99", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.1.39-essai.1", "0.1.39", -1}, // a pre-release precedes the version
		{"0.1.39", "0.1.39-essai.1", 1},
		{"0.1.39-a", "0.1.39-b", -1},
		{"0.5.0-rc.2", "0.5.0-rc.10", -1}, // numeric identifiers, not lexical
		{"0.5.0-rc.10", "0.5.0-rc.2", 1},
		{"0.5.0-rc.2", "0.5.0", -1},
		{"0.5.0-rc.1", "0.5.0-rc.1.1", -1},
	} {
		r, ok := CompareVersions(c.a, c.b)
		if !ok || r != c.r {
			t.Errorf("ComparerVersions(%q, %q) = %d, %v ; attendu %d", c.a, c.b, r, ok, c.r)
		}
	}
	for _, c := range [][2]string{{"", "0.1.39"}, {"0.1.39", "dev"}, {"0.1", "0.1.0"}, {"v0.1.36", "0.1.39"}} {
		if _, ok := CompareVersions(c[0], c[1]); ok {
			t.Errorf("ComparerVersions(%q, %q) : lisible", c[0], c[1])
		}
	}
	if !Older("0.1.36", "0.1.39") || Older("0.1.39", "0.1.39") || Older("0.1.40", "0.1.39") ||
		Older("", "0.1.39") || Older("dev", "0.1.39") {
		t.Fatal("PlusAncienne : strictement plus ancienne, et lisible des deux côtés")
	}
}

func TestAgoraImage(t *testing.T) {
	bin := `C:\Users\clara\.odea\bin`
	for _, p := range []string{
		`C:\Users\clara\.odea\bin\odea.exe`,
		`c:\users\CLARA\.odea\bin\AGORA.EXE`, // Windows : casse indifférente
		`C:\Users\clara\.odea\bin\odea.exe.precedent`,
		`C:\Users\clara\.odea\bin\odea.exe.ancien-ab12`,
		`C:/Users/clara/.odea/bin/odea.exe`,
	} {
		if !AgoraImage(p, bin) {
			t.Errorf("%s : refusé", p)
		}
	}
	for _, p := range []string{
		"",
		`C:\Windows\System32\conhost.exe`,
		`C:\Users\clara\.odea\bin\autre.exe`,
		`C:\Users\clara\.odea\bin\agoraX.exe`,
		`C:\Users\clara\.odea\odea.exe`,             // pas dans bin
		`C:\Users\clara\.odea\bin\sous\odea.exe`,    // plus profond
		`C:\Users\clara\.odea\bin-autre\odea.exe`,   // dossier voisin
		`D:\essai\odea.exe`,                         // une compilation
		`C:\Users\clara\.odea\bin\..\bin2\odea.exe`, // détour
	} {
		if AgoraImage(p, bin) {
			t.Errorf("%s : accepté", p)
		}
	}
	if !AgoraImage("/home/x/.odea/bin/odea", "/home/x/.odea/bin") || !AgoraImage("/home/x/.odea/bin/odea.precedent", "/home/x/.odea/bin/") {
		t.Error("forme Unix refusée")
	}
	if AgoraImage("/home/x/.odea/bin/odea", "") {
		t.Error("dossier vide : accepté")
	}
}

func TestReadLockPID(t *testing.T) {
	for raw, pid := range map[string]int{"38612": 38612, " 38612\n": 38612, "": 0, "abc": 0, "-4": 0, "0": 0, "12 13": 0} {
		if p := ReadLockPID([]byte(raw)); p != pid {
			t.Errorf("%q → %d, attendu %d", raw, p, pid)
		}
	}
}

func TestDecideHandover(t *testing.T) {
	t0 := time.Date(2026, 10, 9, 18, 2, 29, 0, time.UTC)
	// The Windows machine's case: 0.1.36 (pid 38612, started at 19:29 Paris
	// time) holds the lock, the socket does not answer; 0.1.39 has just been
	// installed.
	trial := State{Trial: "0.1.39", Previous: "0.1.36", Since: t0}
	oldest := Holder{PID: 38612, Self: 44540, ImageInBin: true, Created: t0.Add(-33 * time.Minute)}

	cases := []struct {
		name   string
		v      string
		d      Holder
		e      State
		action Action
		vd     string
		reason string
	}{
		{"socket muette, essai noté, détenteur antérieur à l'installation", "0.1.39", oldest, trial, Finish, "0.1.36", ""},
		{"la socket dit sa version, plus ancienne, sans signal d'arrêt", "0.1.39",
			Holder{PID: 38612, Self: 1, ImageInBin: true, SocketVersion: "0.1.36"}, State{}, Finish, "0.1.36", ""},
		{"la socket sait s'arrêter : on le lui demande d'abord", "0.1.40",
			Holder{PID: 38612, Self: 1, SocketVersion: "0.1.39", ShutdownSignal: true}, State{}, RequestShutdown, "0.1.39", ""},
		{"même version : refus, comme avant", "0.1.39",
			Holder{PID: 38612, Self: 1, ImageInBin: true, SocketVersion: "0.1.39", ShutdownSignal: true}, State{}, Refuse, "0.1.39", "same version"},
		{"version plus récente (après un retour arrière) : refus", "0.1.36",
			Holder{PID: 38612, Self: 1, ImageInBin: true, SocketVersion: "0.1.39"}, State{}, Refuse, "0.1.39", "newer version"},
		{"socket muette, pas d'essai noté : version inconnue, refus", "0.1.39", oldest, State{}, Refuse, "", "unknown"},
		{"socket muette, essai d'une autre version : refus", "0.1.39", oldest,
			State{Trial: "0.1.40", Previous: "0.1.39", Since: t0}, Refuse, "", "unknown"},
		{"socket muette, détenteur lancé APRÈS l'installation : refus", "0.1.39",
			Holder{PID: 38612, Self: 1, ImageInBin: true, Created: t0.Add(time.Second)}, trial, Refuse, "", "unknown"},
		{"socket muette, heure de création inconnue : refus", "0.1.39",
			Holder{PID: 38612, Self: 1, ImageInBin: true}, trial, Refuse, "", "unknown"},
		{"plus ancien mais exécutable hors de ~/.odea/bin : jamais terminé", "0.1.39",
			Holder{PID: 38612, Self: 1, SocketVersion: "0.1.36"}, State{}, Refuse, "0.1.36", "never terminated"},
		{"pid illisible : refus", "0.1.39", Holder{PID: 0, Self: 1, ImageInBin: true, SocketVersion: "0.1.36"}, State{}, Refuse, "", "unreadable"},
		{"pid 4 (système) : refus", "0.1.39", Holder{PID: 4, Self: 1, ImageInBin: true, SocketVersion: "0.1.36"}, State{}, Refuse, "", "unreadable"},
		{"son propre pid : refus", "0.1.39", Holder{PID: 77, Self: 77, ImageInBin: true, SocketVersion: "0.1.36"}, State{}, Refuse, "", "itself"},
		{"cette version illisible (compilation) : refus", "dev",
			Holder{PID: 38612, Self: 1, ImageInBin: true, SocketVersion: "0.1.36"}, State{}, Refuse, "0.1.36", "unreadable"},
	}
	for _, c := range cases {
		d := DecideHandover(c.v, c.d, c.e)
		if d.Action != c.action || d.HolderVersion != c.vd || !strings.Contains(d.Reason, c.reason) {
			t.Errorf("%s : %+v ; attendu geste %v, version %q, raison contenant %q", c.name, d, c.action, c.vd, c.reason)
		}
		if d.Reason == "" {
			t.Errorf("%s : raison vide", c.name)
		}
	}
	// After a stop request that had no effect: terminate, if the executable
	// really is an agora from ~/.odea/bin; otherwise refusal.
	after := Holder{PID: 38612, Self: 1, ImageInBin: true, SocketVersion: "0.1.39", ShutdownSignal: true, RequestMade: true}
	if d := DecideHandover("0.1.40", after, State{}); d.Action != Finish {
		t.Errorf("demande faite sans effet : %+v", d)
	}
	after.ImageInBin = false
	if d := DecideHandover("0.1.40", after, State{}); d.Action != Refuse {
		t.Errorf("demande faite sans effet, image inconnue : %+v", d)
	}
}

func TestAcceptShutdown(t *testing.T) {
	// The connector in place only accepts to stop for a version strictly
	// newer than its own.
	for _, c := range []struct {
		self, purpose string
		ok            bool
	}{{"0.1.39", "0.1.40", true}, {"0.1.39", "0.1.39", false}, {"0.1.40", "0.1.39", false}, {"0.1.39", "", false}, {"dev", "0.1.40", false}} {
		if ok, reason := AcceptShutdown(c.self, c.purpose); ok != c.ok || reason == "" {
			t.Errorf("AccepterArret(%q, %q) = %v, %q", c.self, c.purpose, ok, reason)
		}
	}
}

// A start that did not take the lock does not count.
func TestAtStartupLock(t *testing.T) {
	t0 := time.Date(2026, 10, 9, 18, 2, 29, 0, time.UTC)
	e := State{Trial: "0.1.39", Previous: "0.1.36", Since: t0}
	// The observation: three departures on the held lock, the last 78 s
	// after the installation. None counts, no rollback.
	for _, s := range []time.Duration{time.Second, 26 * time.Second, 78 * time.Second} {
		var rev bool
		if e, rev = AtStartupLock(e, "0.1.39", t0.Add(s), false); rev || len(e.Startups) != 0 {
			t.Fatalf("échec de verrou compté à +%s : %d, retour %v", s, len(e.Startups), rev)
		}
	}
	// The lock taken: counted as before (AtStartup).
	e2, rev := AtStartupLock(e, "0.1.39", t0.Add(5*time.Second), true)
	if rev || len(e2.Startups) != 1 {
		t.Fatalf("verrou pris : %d démarrages, retour %v", len(e2.Startups), rev)
	}
}

func TestFallbackReason(t *testing.T) {
	t0 := time.Date(2026, 10, 9, 18, 2, 29, 0, time.UTC)
	three := []time.Time{t0.Add(time.Second), t0.Add(10 * time.Second), t0.Add(20 * time.Second), t0.Add(30 * time.Second)}
	if r := FallbackReason(State{Since: t0, Startups: three}, t0.Add(30*time.Second)); r != "4 startups in less than 5m0s" {
		t.Errorf("relances : %q", r)
	}
	if r := FallbackReason(State{Since: t0, Startups: []time.Time{t0.Add(78 * time.Second)}}, t0.Add(78*time.Second)); r != "not ready 78 s after installation" {
		t.Errorf("délai : %q", r)
	}
}

// The socket says "connecteur 1" — the version of the local socket, the same
// in all versions up to 0.1.39 —, never the version of the binary. Only a
// semver "version" field is one.
func TestPingVersion(t *testing.T) {
	for _, c := range []struct {
		name string
		rep  map[string]any
		v    string
	}{
		{"l'Alien : 0.1.36 répond « 1 »", map[string]any{"code": int64(0), "sortie": "pong", "connecteur": "1", "signaux": []any{}}, ""},
		{"0.1.39 : « 1 » et le signal arreter", map[string]any{"connecteur": "1", "signaux": []any{"arreter"}}, ""},
		{"à partir de 0.1.40 : le champ version", map[string]any{"connecteur": "1", "version": "0.1.40"}, "0.1.40"},
		{"une préversion", map[string]any{"connecteur": "1", "version": "0.1.40-essai.1"}, "0.1.40-essai.1"},
		{"une compilation locale", map[string]any{"connecteur": "1", "version": "dev"}, ""},
		{"un nombre", map[string]any{"version": int64(1)}, ""},
		{"socket muette", nil, ""},
	} {
		if v := PingVersion(c.rep); v != c.v {
			t.Errorf("%s : %q, attendu %q", c.name, v, c.v)
		}
	}
}

func TestDecideHandoverSocketVersionOldProtocol(t *testing.T) {
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	// The observation on the Windows machine: 0.1.36 (pid 44540) holds the
	// lock, its socket answers "1"; maj.json: 0.1.39 on trial, 0.1.36
	// replaced.
	alien := Holder{PID: 44540, Self: 43768, ImageInBin: true, Created: t0.Add(-50 * time.Minute), SocketVersion: "1"}
	trial := State{Trial: "0.1.39", Previous: "0.1.36", Since: t0}
	if d := DecideHandover("0.1.39", alien, trial); d.Action != Finish || d.HolderVersion != "0.1.36" {
		t.Fatalf("Alien 0.1.36 → 0.1.39 : %+v ; attendu terminer 0.1.36", d)
	}
	// Same safeguards as with a silent socket: executable outside bin,
	// started after the installation, trial of another version → refusal.
	outsideBin := alien
	outsideBin.ImageInBin = false
	if d := DecideHandover("0.1.39", outsideBin, trial); d.Action != Refuse || !strings.Contains(d.Reason, "never terminated") {
		t.Errorf("hors de bin : %+v", d)
	}
	after := alien
	after.Created = t0.Add(time.Second)
	if d := DecideHandover("0.1.39", after, trial); d.Action != Refuse || !strings.Contains(d.Reason, "unknown") {
		t.Errorf("lancé après l'installation : %+v", d)
	}
	if d := DecideHandover("0.1.39", alien, State{}); d.Action != Refuse || !strings.Contains(d.Reason, "unknown") {
		t.Errorf("sans essai noté : %+v", d)
	}
	// 0.1.39 → 0.1.40: 0.1.39 also says "1", but knows arreter.
	t1 := t0.Add(24 * time.Hour)
	v39 := Holder{PID: 43768, Self: 5000, ImageInBin: true, Created: t1.Add(-time.Hour), SocketVersion: "1", ShutdownSignal: true}
	e40 := State{Trial: "0.1.40", Previous: "0.1.39", Since: t1}
	if d := DecideHandover("0.1.40", v39, e40); d.Action != RequestShutdown || d.HolderVersion != "0.1.39" {
		t.Errorf("0.1.39 → 0.1.40 : %+v ; attendu demander l'arrêt", d)
	}
	v39.RequestMade = true
	if d := DecideHandover("0.1.40", v39, e40); d.Action != Finish {
		t.Errorf("0.1.39 → 0.1.40, demande sans effet : %+v", d)
	}
}

func TestDecideHandoverMissingHolder(t *testing.T) {
	// The pid of the lock no longer exists: stale lock, wait for the system
	// to release it; nothing is terminated.
	d := DecideHandover("0.1.40", Holder{PID: 44540, Self: 1, Missing: true, ImageInBin: true, SocketVersion: "0.1.36"}, State{})
	if d.Action != Wait || !strings.Contains(d.Reason, "no longer exists") {
		t.Fatalf("%+v", d)
	}
}

// fakeHandover: the takeover operations, simulated, on a fake clock.
type fakeHandover struct {
	t            time.Time
	freeAt       time.Time // the lock is released at this time (zero: never)
	taken        int
	trials       int
	det          func(time.Time) Holder
	requests     int
	terminated   []int
	errTermed    error
	afterTerm    time.Duration // the lock is released this long after Finish
	afterRequest time.Duration // ... after the stop request (zero: never)
	journal      []string
}

func (f *fakeHandover) TakeLock() bool {
	f.trials++
	if !f.freeAt.IsZero() && !f.t.Before(f.freeAt) {
		f.taken++
		return true
	}
	return false
}
func (f *fakeHandover) Observed() Holder { return f.det(f.t) }
func (f *fakeHandover) RequestShutdown() {
	f.requests++
	if f.afterRequest > 0 {
		f.freeAt = f.t.Add(f.afterRequest)
	}
}
func (f *fakeHandover) Finish(pid int) error {
	f.terminated = append(f.terminated, pid)
	if f.errTermed != nil {
		return f.errTermed
	}
	f.freeAt = f.t.Add(f.afterTerm)
	return nil
}
func (f *fakeHandover) Now() time.Time        { return f.t }
func (f *fakeHandover) Sleep(d time.Duration) { f.t = f.t.Add(d) }
func (f *fakeHandover) Journal(l string)      { f.journal = append(f.journal, l) }

func (f *fakeHandover) text() string { return strings.Join(f.journal, "\n") }

func TestHandOverAlien(t *testing.T) {
	// The real case replayed: socket "1", maj.json 0.1.36 replaced → the
	// holder is terminated and the lock taken.
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	f := &fakeHandover{t: t0, afterTerm: 300 * time.Millisecond, det: func(time.Time) Holder {
		return Holder{PID: 44540, Self: 43768, ImageInBin: true, Created: t0.Add(-time.Hour), SocketVersion: "1"}
	}}
	r := HandOver("0.1.39", f, State{Trial: "0.1.39", Previous: "0.1.36", Since: t0.Add(-time.Second)})
	if !r.Taken || f.taken != 1 || len(f.terminated) != 1 || f.terminated[0] != 44540 {
		t.Fatalf("%+v pris %d, terminés %v\n%s", r, f.taken, f.terminated, f.text())
	}
	if !strings.Contains(f.text(), "handover: connector 0.1.36 (pid 44540) holds the lock") ||
		!strings.Contains(f.text(), "handover complete: this instance (0.1.39, pid 43768) replaces connector 0.1.36 (pid 44540, terminated)") {
		t.Errorf("journal :\n%s", f.text())
	}
}

func TestHandOverHolderExitsByItself(t *testing.T) {
	// The observation: the holder's version is unknown (refusal as before),
	// and it exits on its own ("fichiers du connecteur changes") 4 s later:
	// the new instance retries and takes the lock; nothing is terminated.
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	f := &fakeHandover{t: t0, freeAt: t0.Add(4 * time.Second), det: func(time.Time) Holder {
		return Holder{PID: 44540, Self: 43768, ImageInBin: true, SocketVersion: "1"}
	}}
	r := HandOver("0.1.39", f, State{})
	if !r.Taken || len(f.terminated) != 0 || f.requests != 0 || f.trials < 2 {
		t.Fatalf("%+v terminés %v demandes %d essais %d\n%s", r, f.terminated, f.requests, f.trials, f.text())
	}
	if !strings.Contains(f.text(), "retrying lock for 30 s") ||
		!strings.Contains(f.text(), "handover complete: lock released (holder pid 44540 exited on its own)") {
		t.Errorf("journal :\n%s", f.text())
	}
}

func TestHandOverStaleLock(t *testing.T) {
	// The pid written in the lock no longer exists: wait for the system to
	// release it, then take it.
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	f := &fakeHandover{t: t0, freeAt: t0.Add(time.Second), det: func(time.Time) Holder {
		return Holder{PID: 44540, Self: 43768, Missing: true}
	}}
	if r := HandOver("0.1.39", f, State{}); !r.Taken || len(f.terminated) != 0 {
		t.Fatalf("%+v %v\n%s", r, f.terminated, f.text())
	}
	if !strings.Contains(f.text(), "no longer exists") {
		t.Errorf("journal :\n%s", f.text())
	}
}

func TestHandOverSameVersionBounded(t *testing.T) {
	// Same version that stays: never terminated, lock never taken, and the
	// wait is bounded to LockRetakeTimeout.
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	f := &fakeHandover{t: t0, det: func(time.Time) Holder {
		return Holder{PID: 44540, Self: 43768, ImageInBin: true, SocketVersion: "0.1.40", ShutdownSignal: true}
	}}
	r := HandOver("0.1.40", f, State{})
	if r.Taken || f.taken != 0 || len(f.terminated) != 0 || f.requests != 0 {
		t.Fatalf("%+v pris %d terminés %v demandes %d", r, f.taken, f.terminated, f.requests)
	}
	if e := f.t.Sub(t0); e < LockRetakeTimeout || e > LockRetakeTimeout+time.Second {
		t.Errorf("attente %s, attendu %s", e, LockRetakeTimeout)
	}
	if r.Decision.Action != Refuse || !strings.Contains(r.Decision.Reason, "same version") || r.Holder.PID != 44540 {
		t.Errorf("dernière décision : %+v", r)
	}
	// One line per decision, not one per try.
	if n := strings.Count(f.text(), "same version"); n != 1 {
		t.Errorf("%d lignes « même version » :\n%s", n, f.text())
	}
}

func TestHandOverRequestIgnoredThenTerminate(t *testing.T) {
	// 0.1.39 → 0.1.40: stop requested once; without effect after
	// WaitShutdownRequested, the holder is terminated (only once).
	t0 := time.Date(2026, 10, 10, 18, 0, 0, 0, time.UTC)
	f := &fakeHandover{t: t0, afterTerm: time.Second, det: func(time.Time) Holder {
		return Holder{PID: 43768, Self: 5000, ImageInBin: true, Created: t0.Add(-time.Hour), SocketVersion: "1", ShutdownSignal: true}
	}}
	r := HandOver("0.1.40", f, State{Trial: "0.1.40", Previous: "0.1.39", Since: t0.Add(-time.Second)})
	if !r.Taken || f.requests != 1 || len(f.terminated) != 1 {
		t.Fatalf("%+v demandes %d terminés %v\n%s", r, f.requests, f.terminated, f.text())
	}
	if e := f.t.Sub(t0); e < WaitShutdownRequested {
		t.Errorf("terminé après %s seulement", e)
	}
	// Stop on request that takes effect: nothing is terminated.
	f = &fakeHandover{t: t0, afterRequest: 2 * time.Second, det: f.det}
	r = HandOver("0.1.40", f, State{Trial: "0.1.40", Previous: "0.1.39", Since: t0.Add(-time.Second)})
	if !r.Taken || f.requests != 1 || len(f.terminated) != 0 ||
		!strings.Contains(f.text(), "handover complete: connector 0.1.39 (pid 43768) stopped on request") {
		t.Fatalf("%+v demandes %d terminés %v\n%s", r, f.requests, f.terminated, f.text())
	}
}

func TestHandOverTerminateFails(t *testing.T) {
	// The stop fails: no second try on this pid, bounded wait, refusal.
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	f := &fakeHandover{t: t0, errTermed: errors.New("accès refusé"), det: func(time.Time) Holder {
		return Holder{PID: 44540, Self: 43768, ImageInBin: true, SocketVersion: "0.1.36"}
	}}
	r := HandOver("0.1.39", f, State{})
	if r.Taken || len(f.terminated) != 1 || !strings.Contains(f.text(), "accès refusé") {
		t.Fatalf("%+v %v\n%s", r, f.terminated, f.text())
	}
}

func TestHandOverNewHolder(t *testing.T) {
	// The pid of the lock changes during the wait (another instance took
	// it): the decision is made again for it; same version → never
	// terminated, and the first holder is not either.
	t0 := time.Date(2026, 10, 9, 18, 19, 50, 0, time.UTC)
	f := &fakeHandover{t: t0, errTermed: errors.New("x"), det: func(n time.Time) Holder {
		if n.Sub(t0) < 2*time.Second {
			return Holder{PID: 44540, Self: 43768, ImageInBin: true, SocketVersion: "1"} // unknown
		}
		return Holder{PID: 50000, Self: 43768, ImageInBin: true, SocketVersion: "0.1.39"}
	}}
	r := HandOver("0.1.39", f, State{})
	if r.Taken || len(f.terminated) != 0 || r.Holder.PID != 50000 || !strings.Contains(r.Decision.Reason, "same version") {
		t.Fatalf("%+v %v\n%s", r, f.terminated, f.text())
	}
}
