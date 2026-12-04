package zcode

// Tests of the read-failure fix: a failure to read the database is logged with its
// exact error, the immutable=1 fallback reads the consolidated data (without the
// WAL), and the throttle only says one line per session and per change of error —
// not one per measurement.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// captureStderr: what the log wrote during f (metricJournal goes there).
func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	f()
	w.Close()
	os.Stderr = old
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// journalLines: the log lines, empty ones set aside.
func journalLines(s string) []string {
	var l []string
	for _, x := range strings.Split(s, "\n") {
		if strings.TrimSpace(x) != "" {
			l = append(l, x)
		}
	}
	return l
}

// errFakeRo: the exact error the fake driver returns to every query.
var errFakeRo = errors.New("faux pilote : la lecture ro est refusée")

// fakeDriverRo: a driver that fails every query — mode=ro failing (on Windows,
// modernc refuses the hot database), set by refuseRo to see the fallback.
type fakeDriverRo struct{}

func (fakeDriverRo) Connect(context.Context) (driver.Conn, error) { return fakeConnRo{}, nil }
func (fakeDriverRo) Driver() driver.Driver                        { return fakeDrRo{} }

type fakeDrRo struct{}

func (fakeDrRo) Open(string) (driver.Conn, error) { return fakeConnRo{}, nil }

type fakeConnRo struct{}

func (fakeConnRo) Prepare(string) (driver.Stmt, error) { return nil, errFakeRo }
func (fakeConnRo) Close() error                        { return nil }
func (fakeConnRo) Begin() (driver.Tx, error)           { return nil, errFakeRo }

// refuseRo: every mode=ro opening fails (fake driver), the rest passes — the
// immutable fallback carries mode=ro too, it must not be targeted.
func refuseRo(t *testing.T) {
	t.Helper()
	old := openBase
	openBase = func(uri string) (*sql.DB, error) {
		if strings.Contains(uri, "mode=ro") && !strings.Contains(uri, "immutable=1") {
			return sql.OpenDB(fakeDriverRo{}), nil
		}
		return old(uri)
	}
	t.Cleanup(func() { openBase = old })
}

// readableBase: a ZCode database in order — a completed request, an assistant message,
// a closed turn: enough to read a full measurement.
func readableBase(t *testing.T) string {
	t.Helper()
	base := filepath.Join(t.TempDir(), "db.sqlite")
	db, err := sql.Open("sqlite", "file:"+base+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, c := range []string{
		"CREATE TABLE model_usage (session_id TEXT, query_source TEXT, status TEXT, model_id TEXT," +
			" input_tokens INT, cache_read_input_tokens INT, cache_creation_input_tokens INT," +
			" output_tokens INT, started_at INT, variant TEXT)",
		"CREATE TABLE message (session_id TEXT, time_created INT, time_updated INT, data TEXT)",
		"CREATE TABLE turn_usage (session_id TEXT, completed_at INT)",
	} {
		if _, err := db.Exec(c); err != nil {
			t.Fatalf("%s : %v", c, err)
		}
	}
	ms := time.Now().UnixMilli()
	inserts := []string{
		fmt.Sprintf("INSERT INTO model_usage (session_id, query_source, status, model_id, input_tokens,"+
			" cache_read_input_tokens, cache_creation_input_tokens, output_tokens, started_at, variant)"+
			" VALUES ('s', 'main_turn', 'completed', 'compte/glm-5.3', 12000, 8000, 1000, 300, %d, 'high')", ms),
		fmt.Sprintf("INSERT INTO message (session_id, time_created, time_updated, data)"+
			" VALUES ('s', %d, %d, '{\"role\":\"assistant\",\"finish\":\"stop\",\"time\":{\"completed\":%d}}')",
			ms, ms, time.Now().Unix()),
		fmt.Sprintf("INSERT INTO turn_usage (session_id, completed_at) VALUES ('s', %d)", ms),
	}
	for _, insert := range inserts {
		if _, err := db.Exec(insert); err != nil {
			t.Fatalf("%s : %v", insert, err)
		}
	}
	if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	return base
}

// TestReadMetricFailureLogged: database absent — the failure is said with its exact
// error (mode=ro, then the fallback which fails too), and is not repeated on the next
// round: the throttle holds.
func TestReadMetricFailureLogged(t *testing.T) {
	base := filepath.Join(t.TempDir(), "absente.sqlite")
	var m *Metric
	journal := captureStderr(t, func() { m, _ = ReadMetric(base, "s") })
	if m != nil {
		t.Fatalf("mesure inattendue sur base absente : %+v", m)
	}
	l := journalLines(journal)
	if len(l) != 2 {
		t.Fatalf("2 lignes attendues (mode=ro, repli), %d :\n%s", len(l), journal)
	}
	if !strings.Contains(l[0], "measure s: mode=ro read failed (") ||
		!strings.Contains(l[0], "file://") { // the DSN used is said
		t.Errorf("l'échec ro sans son erreur ni son DSN : %s", l[0])
	}
	if !strings.Contains(l[0], "unable to open database file") {
		t.Errorf("l'erreur exacte du pilote attendue : %s", l[0])
	}
	if !strings.Contains(l[1], "immutable=1 fallback also failed (") ||
		!strings.Contains(l[1], "immutable=1") {
		t.Errorf("l'échec du repli sans son DSN : %s", l[1])
	}
	var m2 *Metric
	stillThere := captureStderr(t, func() { m2, _ = ReadMetric(base, "s") })
	if m2 != nil {
		t.Fatalf("mesure inattendue : %+v", m2)
	}
	if l2 := journalLines(stillThere); len(l2) != 0 {
		t.Errorf("la même erreur redite %d fois :\n%s", len(l2), stillThere)
	}
}

// TestReadMetricChangedFailureSaid: the same session, another error (the database exists
// but is not one) — the line is said again, the throttle only silences the identical
// error.
func TestReadMetricChangedFailureSaid(t *testing.T) {
	base := filepath.Join(t.TempDir(), "db.sqlite")
	first := captureStderr(t, func() { ReadMetric(base, "s") })
	if l := journalLines(first); len(l) != 2 {
		t.Fatalf("2 lignes attendues sur base absente, %d :\n%s", len(l), first)
	}
	if err := os.WriteFile(base, []byte("n'est pas une base sqlite, juste des octets"), 0o600); err != nil {
		t.Fatal(err)
	}
	secondOne := captureStderr(t, func() { ReadMetric(base, "s") })
	l := journalLines(secondOne)
	if len(l) != 2 {
		t.Fatalf("l'erreur changée doit se redire (2 lignes), %d :\n%s", len(l), secondOne)
	}
	if l[0] == journalLines(first)[0] || !strings.Contains(l[0], "mode=ro read failed") {
		t.Errorf("la nouvelle erreur ro non dite : %s", l[0])
	}
}

// TestReadMetricImmutableFallback: mode=ro fails, immutable=1 reads — the measurement
// lives on the consolidated data, said once; on the next round, it is still alive
// and the log stays silent.
func TestReadMetricImmutableFallback(t *testing.T) {
	base := readableBase(t)
	refuseRo(t)
	var m *Metric
	journal := captureStderr(t, func() { m, _ = ReadMetric(base, "s") })
	if m == nil {
		t.Fatal("le repli immutable=1 devait lire le consolidé")
	}
	if m.Model != "compte/glm-5.3" || !m.WithContext || m.Context != 12000 || m.Reasoning != "high" {
		t.Errorf("mesure lue par le repli incomplète : %+v", m)
	}
	if !m.WithActivity || m.InTurn {
		t.Errorf("activité inattendue : %+v (en tour : %v)", m.Activity, m.InTurn)
	}
	if m.Tokens == nil || m.Tokens.Requests != 1 || m.Tokens.Input != 3000 || m.Tokens.Output != 300 ||
		m.Tokens.CacheRead != 8000 || m.Tokens.CacheWrite != 1000 {
		t.Errorf("tokens du repli inattendus : %+v", m.Tokens)
	}
	l := journalLines(journal)
	if len(l) != 2 {
		t.Fatalf("2 lignes attendues (échec ro, repli retenu), %d :\n%s", len(l), journal)
	}
	if !strings.Contains(l[0], "mode=ro read failed (") ||
		!strings.Contains(l[0], "): "+errFakeRo.Error()) {
		t.Errorf("l'erreur exacte du pilote attendue : %s", l[0])
	}
	if !strings.Contains(l[1], "immutable=1 fallback") || !strings.Contains(l[1], "consolidated") {
		t.Errorf("le repli retenu non dit : %s", l[1])
	}
	var m2 *Metric
	stillThere := captureStderr(t, func() { m2, _ = ReadMetric(base, "s") })
	if m2 == nil || m2.Model != "compte/glm-5.3" {
		t.Fatalf("la mesure devait vivre sur le consolidé : %+v", m2)
	}
	if l2 := journalLines(stillThere); len(l2) != 0 {
		t.Errorf("le repli stable devait se taire, %d lignes :\n%s", len(l2), stillThere)
	}
}
