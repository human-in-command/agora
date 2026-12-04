package zcode

// Access to ZCode's local database (extracted from zcode.go, which mixed this SQLite
// access with session detection/scope): read-only, through a pure Go SQLite
// (modernc.org/sqlite, without cgo: cross-compilation holds) —
// `~/.zcode/cli/db/db.sqlite`, table `session` (the session exists, is not archived,
// its CLI version) and `model_usage`/`turn_usage` (model, context, last turn).

import (
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // the "sqlite" driver, pure Go

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// baseURI: the `file:` URI of the database, independent of the OS running it —
// `url.URL` rendered `file://C:%5CUsers%5C…` from a Windows path ("C:" taken for an
// authority, which SQLite refuses: "invalid uri authority"). Windows: a drive path
// becomes `/C:/…` (rendered `file:///C:/…`), a UNC `\\host\share` puts the host as
// authority (`file://host/share/…`); other OSes: unchanged. Pure: tested on a table
// of paths from Linux.
func baseURI(osNom, base string) string {
	if osNom != "windows" {
		return (&url.URL{Scheme: "file", Path: base}).String()
	}
	base = strings.ReplaceAll(base, `\`, "/")
	if strings.HasPrefix(base, "//") {
		if host, rest, ok := strings.Cut(strings.TrimPrefix(base, "//"), "/"); ok {
			return (&url.URL{Scheme: "file", Host: host, Path: "/" + rest}).String()
		}
	}
	if len(base) > 1 && base[1] == ':' {
		base = "/" + base
	}
	return (&url.URL{Scheme: "file", Path: base}).String()
}

// dsn: the URI of the database read-only, with the lock wait timeout.
func dsn(base string, timeout time.Duration) string {
	return baseURI(runtime.GOOS, base) + "?mode=ro&_pragma=busy_timeout(" + strconv.Itoa(int(timeout.Milliseconds())) + ")"
}

// dsnImmutable: the fallback URI — `immutable=1`: the database is considered
// immutable, the WAL is not even opened, we read the consolidated data; no lock is
// taken, no busy_timeout. `mode=ro` too: without it, the driver would open for
// writing and create the absent database.
func dsnImmutable(base string) string {
	return baseURI(runtime.GOOS, base) + "?mode=ro&immutable=1"
}

// line: one result row, or nil (absent or unreadable database). A busy database (a
// live turn writing) is retried a little: `essais` times.
func line(base string, trials int, pause, timeout time.Duration, query string, args ...any) []any {
	for i := 0; i < trials; i++ {
		r, err := lineOnce(base, timeout, query, args...)
		if err == nil {
			return r
		}
		if err == sql.ErrNoRows {
			return nil
		}
		time.Sleep(pause)
	}
	return nil
}

func lineOnce(base string, timeout time.Duration, query string, args ...any) ([]any, error) {
	db, err := sql.Open("sqlite", dsn(base, timeout))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, sql.ErrNoRows
	}
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	return values, nil
}

// text: a column value like Python (`str`), ok false if NULL or not text.
func text(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case []byte:
		return string(x), true
	}
	return "", false
}

func integer(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	case []byte:
		n, err := strconv.ParseInt(string(x), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// ReadMetric follows `mesure`: model and context of the last `main_turn` request,
// in the middle of a turn if the last turn is `running`; nil if nothing. `Le`:
// `started_at` of the request that carries the value — when it was taken.
// A database that cannot be read no longer returns a silent nil — the exact failure
// goes to the log (throttled), then `immutable=1` is tried: the consolidated data,
// without the WAL. The failure is also returned (`echec`, the sentence of the last
// attempt) — the reason goes up to Agora instead of a measurement silently absent.
func ReadMetric(base, sessionID string) (*Metric, string) {
	dRo := dsn(base, time.Second)
	m, err := readMetric(dRo, sessionID)
	if err == nil {
		return m, ""
	}
	if sayMetric(base, sessionID, "lecture", err.Error()) {
		metricJournal("measure %s: mode=ro read failed (%s): %v — trying immutable=1", sessionID, dRo, err)
	}
	dImm := dsnImmutable(base)
	m, err = readMetric(dImm, sessionID)
	if err == nil {
		if sayMetric(base, sessionID, "repli", "consolide") {
			metricJournal("measure %s: immutable=1 fallback — reading consolidated DB without WAL", sessionID)
		}
		return m, ""
	}
	if sayMetric(base, sessionID, "repli", err.Error()) {
		metricJournal("measure %s: immutable=1 fallback also failed (%s): %v — metric silent", sessionID, dImm, err)
	}
	return nil, err.Error()
}

// openBase: the database opened by the SQLite driver; tests replace it (a fake
// driver that makes reading fail).
var openBase = func(uri string) (*sql.DB, error) {
	return sql.Open("sqlite", uri)
}

// readMetric: the measurement through a database URI; the error when the database
// cannot be read (the failure goes up instead of being swallowed).
func readMetric(uri, sessionID string) (*Metric, error) {
	db, err := openBase(uri)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	out := &Metric{}
	nothing := true
	var model, entry, start, variant any
	// `variant`, the reasoning level of the turn.
	err = db.QueryRow("SELECT model_id, input_tokens, started_at, variant FROM model_usage "+
		"WHERE session_id = ? AND query_source = 'main_turn' AND status = 'completed' "+
		"ORDER BY started_at DESC LIMIT 1", sessionID).Scan(&model, &entry, &start, &variant)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == nil && pyjson.Truthy(column(model)) {
		out.Model = pyjson.Str(column(model))
		if pyjson.Truthy(column(entry)) {
			out.Context, _ = integer(entry)
		}
		out.WithContext = true
		nothing = false
		if v, ok := text(variant); ok {
			out.Reasoning = v
		}
		if n, ok := integer(start); ok && n > 0 {
			out.At = ISODate(intToInstant(n))
		}
	}
	// the turn state from the last message, more than from turn_usage.
	d, err := readLast(db, sessionID)
	if err != nil {
		return nil, err
	}
	if d.WithMessage {
		var known bool
		out.Activity, out.InTurn, known = ActivityOf(d, time.Now())
		out.WithActivity, out.WithTr = known, known
		nothing = false
	}
	if t, err := readTokens(db, sessionID); err != nil {
		return nil, err
	} else if t != nil {
		out.Tokens = t
		nothing = false
	}
	if nothing {
		return nil, nil
	}
	return out, nil
}

// metricJournal: one line in the service log. The measurement does not have the
// tool's injected log (ReadMetric also serves outside the connector): the process's
// standard error, that of the connector — on Windows, it is redirected to agora.log
// before it starts.
func metricJournal(format string, a ...any) {
	fmt.Fprintln(os.Stderr, time.Now().Format("2006-01-02T15:04:05")+
		" agora-connecteur: zcode : "+fmt.Sprintf(format, a...))
}

// lastMetricError: the last line said per read — the measurement comes back
// every few seconds, one line per failure would be noise: one per session and per
// change of error is enough. Key: what (read, fallback) \x00 database \x00 session.
var lastMetricError sync.Map

// sayMetric: true when the line is said — the first of its kind, or an error other
// than the last one said.
func sayMetric(base, session, what, line string) bool {
	keyName := what + "\x00" + base + "\x00" + session
	if said, ok := lastMetricError.Load(keyName); ok && said == line {
		return false
	}
	lastMetricError.Store(keyName, line)
	return true
}

// readLast: the last message of the session and the end of the last closed turn —
// reads through the index (session, time_created), never a table scan.
func readLast(db *sql.DB, sessionID string) (Last, error) {
	var d Last
	var role, end, finished, created, modified any
	err := db.QueryRow("SELECT time_created, time_updated, json_extract(data, '$.role'), "+
		"json_extract(data, '$.finish'), json_extract(data, '$.time.completed') FROM message "+
		"WHERE session_id = ? ORDER BY time_created DESC LIMIT 1", sessionID).
		Scan(&created, &modified, &role, &end, &finished)
	if err == sql.ErrNoRows {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	d.WithMessage = true
	d.Role, _ = text(role)
	d.Finish, _ = text(end)
	d.Created, _ = integer(created)
	d.Modified, _ = integer(modified)
	d.Terminated, _ = integer(finished)
	var turnEnded any
	if err := db.QueryRow("SELECT max(completed_at) FROM turn_usage WHERE session_id = ?", sessionID).
		Scan(&turnEnded); err != nil {
		return d, err
	}
	d.LastTurnEnd, _ = integer(turnEnded)
	if d.LastTurnEnd >= d.Created && d.LastTurnEnd > 0 {
		return d, nil
	}
	// The start of the turn in progress: the last user message, among the most recent
	// ones.
	var start any
	if err := db.QueryRow("SELECT max(time_created) FROM (SELECT time_created, data FROM message "+
		"WHERE session_id = ? ORDER BY time_created DESC LIMIT 200) "+
		"WHERE json_extract(data, '$.role') = 'user'", sessionID).Scan(&start); err != nil {
		return d, err
	}
	d.TurnStart, _ = integer(start)
	return d, nil
}

// readTokens: the sum of the session's `model_usage`; nil without a request.
// `input_tokens` counts the cache there: the input excluding cache is derived from
// it.
func readTokens(db *sql.DB, sessionID string) (*contract.Tokens, error) {
	var n, entry, output, read, written any
	err := db.QueryRow("SELECT count(*), "+
		"sum(max(0, coalesce(input_tokens, 0) - coalesce(cache_read_input_tokens, 0) - coalesce(cache_creation_input_tokens, 0))), "+
		"sum(coalesce(output_tokens, 0)), sum(coalesce(cache_read_input_tokens, 0)), "+
		"sum(coalesce(cache_creation_input_tokens, 0)) FROM model_usage WHERE session_id = ?", sessionID).
		Scan(&n, &entry, &output, &read, &written)
	if err != nil {
		return nil, err
	}
	t := &contract.Tokens{WithRequests: true}
	t.Requests, _ = integer(n)
	if t.Requests == 0 {
		return nil, nil
	}
	t.Input, _ = integer(entry)
	t.Output, _ = integer(output)
	t.CacheRead, _ = integer(read)
	t.CacheWrite, _ = integer(written)
	return t, nil
}

// column: a column value as a "Python" value for truthiness.
func column(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case int64:
		return x
	case float64:
		return x
	}
	return v
}

// intToInstant: an integer timestamp of the database, in milliseconds — or in
// seconds before 2001 (the oldest form read).
func intToInstant(n int64) time.Time {
	if n < 1e12 {
		return time.Unix(n, 0)
	}
	return time.UnixMilli(n)
}

// ISODate: an instant in ISO 8601 UTC, the form Agora reads back.
func ISODate(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// Verdict follows `zcode_verdict` (pure): is the ZCode conversation alive? Returns
// (alive, why).
func Verdict(now, lastSign, deadAfterS float64, watch, inMemory bool, timeUpdatedMs float64) (bool, string) {
	if watch {
		return true, "watch active"
	}
	if inMemory {
		return true, "conversation in memory"
	}
	last := lastSign
	if timeUpdatedMs != 0 && timeUpdatedMs/1000.0 > last {
		last = timeUpdatedMs / 1000.0
	}
	age := now - last
	minutes := int64(math.Floor(age / 60)) // int(age // 60)
	if age < deadAfterS {
		return true, fmt.Sprintf("sign of life %d min ago", minutes)
	}
	return false, fmt.Sprintf("ZCode conversation without sign of life for %d min "+
		"(no watch, not in memory, no activity, no incoming message)", minutes)
}
