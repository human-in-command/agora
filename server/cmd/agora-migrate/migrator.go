package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "modernc.org/sqlite"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const copyBatchSize = 2000

// Config controls offline SQLite -> PostgreSQL migration behavior.
type Config struct {
	SQLitePath     string
	PostgresDSN    string
	AutoMigrate    bool
	Truncate       bool
	VerifyOnly     bool
	AttachmentsDir string
	SecretKeys     domain.SecretKeyRing
	ObjectStore    ports.ObjectStore
}

// TableReport summarizes migration and integrity metrics for a single table.
type TableReport struct {
	Table       string `json:"table"`
	SQLiteRows  int64  `json:"sqlite_rows"`
	PGRows      int64  `json:"pg_rows"`
	SQLiteMaxID int64  `json:"sqlite_max_id,omitempty"`
	PGMaxID     int64  `json:"pg_max_id,omitempty"`
	CopiedRows  int64  `json:"copied_rows,omitempty"`
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
}

// Report is the structured summary emitted by agora-migrate.
type Report struct {
	Mode                string        `json:"mode"`
	SQLiteSchemaVersion int           `json:"sqlite_schema_version"`
	TablesTotal         int           `json:"tables_total"`
	TablesMigrated      int           `json:"tables_migrated"`
	TotalSQLiteRows     int64         `json:"total_sqlite_rows"`
	TotalPGRows         int64         `json:"total_pg_rows"`
	Mismatches          int           `json:"mismatches"`
	SequencesReset      int           `json:"sequences_reset"`
	AttachmentsUploaded int           `json:"attachments_uploaded,omitempty"`
	AttachmentsMissing  int           `json:"attachments_missing,omitempty"`
	DurationMS          int64         `json:"duration_ms"`
	OK                  bool          `json:"ok"`
	Tables              []TableReport `json:"tables"`
}

type attachmentMeta struct {
	id          int64
	objectKey   string
	contentType string
}

type migrateCtx struct {
	secretKeys  domain.SecretKeyRing
	attachments []attachmentMeta
}

// Migrator executes offline SQLite -> PostgreSQL migration and verification.
type Migrator struct {
	cfg   Config
	sqDB  *sql.DB
	pool  *pgxpool.Pool
	specs []tableSpec
}

// NewMigrator opens SQLite strictly read-only and connects to PostgreSQL.
func NewMigrator(ctx context.Context, cfg Config) (*Migrator, error) {
	if strings.TrimSpace(cfg.SQLitePath) == "" {
		return nil, fmt.Errorf("sqlite path is required")
	}
	if strings.TrimSpace(cfg.PostgresDSN) == "" {
		return nil, fmt.Errorf("postgres DSN is required (use --postgres or AGORA_DATABASE_URL)")
	}
	if _, err := os.Stat(cfg.SQLitePath); err != nil {
		return nil, fmt.Errorf("stat sqlite file: %w", err)
	}

	absPath, err := filepath.Abs(cfg.SQLitePath)
	if err != nil {
		return nil, fmt.Errorf("resolve sqlite path: %w", err)
	}
	sqURI := "file:" + (&url.URL{Path: absPath}).EscapedPath() + "?mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)"
	sqDB, err := sql.Open("sqlite", sqURI)
	if err != nil {
		return nil, fmt.Errorf("open sqlite read-only: %w", err)
	}
	sqDB.SetMaxOpenConns(1)
	if err := sqDB.PingContext(ctx); err != nil {
		_ = sqDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	pool, err := postgres.NewPool(ctx, cfg.PostgresDSN)
	if err != nil {
		_ = sqDB.Close()
		return nil, fmt.Errorf("connect postgres: %w", err)
	}

	return &Migrator{
		cfg:   cfg,
		sqDB:  sqDB,
		pool:  pool,
		specs: allTableSpecs(),
	}, nil
}

// Close releases SQLite and PostgreSQL resources.
func (m *Migrator) Close() {
	if m.sqDB != nil {
		_ = m.sqDB.Close()
	}
	if m.pool != nil {
		m.pool.Close()
	}
}

// Run executes either verification-only or full migration + post-verification.
func (m *Migrator) Run(ctx context.Context) (Report, error) {
	start := time.Now()
	report := Report{
		Mode:        "migrate",
		TablesTotal: len(m.specs),
	}
	if m.cfg.VerifyOnly {
		report.Mode = "verify"
	}

	if err := m.sqDB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&report.SQLiteSchemaVersion); err != nil {
		return report, fmt.Errorf("read sqlite user_version: %w", err)
	}

	sqTables, err := m.listSQLiteTables(ctx)
	if err != nil {
		return report, err
	}

	if !m.cfg.VerifyOnly {
		if m.cfg.AutoMigrate {
			if err := postgres.Migrate(ctx, m.pool); err != nil {
				return report, fmt.Errorf("apply postgres migrations: %w", err)
			}
		}

		copied, seqReset, attachments, err := m.copyAllTables(ctx, sqTables)
		if err != nil {
			report.DurationMS = time.Since(start).Milliseconds()
			return report, err
		}
		report.SequencesReset = seqReset

		if m.cfg.AttachmentsDir != "" && m.cfg.ObjectStore != nil && len(attachments) > 0 {
			uploaded, missing, err := m.uploadAttachments(ctx, attachments)
			if err != nil {
				report.DurationMS = time.Since(start).Milliseconds()
				return report, err
			}
			report.AttachmentsUploaded = uploaded
			report.AttachmentsMissing = missing
		}

		verifyReport, verifyErr := m.verifyAllTables(ctx, sqTables, copied)
		report.Tables = verifyReport.Tables
		report.TablesMigrated = verifyReport.TablesMigrated
		report.TotalSQLiteRows = verifyReport.TotalSQLiteRows
		report.TotalPGRows = verifyReport.TotalPGRows
		report.Mismatches = verifyReport.Mismatches
		report.OK = verifyReport.Mismatches == 0 && verifyErr == nil
		report.DurationMS = time.Since(start).Milliseconds()
		return report, verifyErr
	}

	verifyReport, verifyErr := m.verifyAllTables(ctx, sqTables, nil)
	report.Tables = verifyReport.Tables
	report.TablesMigrated = verifyReport.TablesMigrated
	report.TotalSQLiteRows = verifyReport.TotalSQLiteRows
	report.TotalPGRows = verifyReport.TotalPGRows
	report.Mismatches = verifyReport.Mismatches
	report.OK = verifyReport.Mismatches == 0 && verifyErr == nil
	report.DurationMS = time.Since(start).Milliseconds()
	return report, verifyErr
}

func (m *Migrator) listSQLiteTables(ctx context.Context) (map[string]bool, error) {
	rows, err := m.sqDB.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, fmt.Errorf("list sqlite tables: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan sqlite table name: %w", err)
		}
		out[name] = true
	}
	return out, rows.Err()
}

func (m *Migrator) listSQLiteColumns(ctx context.Context, table string) (map[string]bool, error) {
	rows, err := m.sqDB.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info("%s")`, table))
	if err != nil {
		return nil, fmt.Errorf("pragma table_info(%s): %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("scan table_info(%s): %w", table, err)
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func resolveSQLiteTable(spec tableSpec, sqTables map[string]bool) (string, bool) {
	for _, candidate := range spec.sqTables {
		if sqTables[candidate] {
			return candidate, true
		}
	}
	return "", false
}

func (m *Migrator) checkTargetEmpty(ctx context.Context, tx pgx.Tx) error {
	var nonEmpty []string
	for _, spec := range m.specs {
		var exists bool
		err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT EXISTS(SELECT 1 FROM "%s" LIMIT 1)`, spec.pgTable)).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check emptiness of %s: %w", spec.pgTable, err)
		}
		if exists {
			nonEmpty = append(nonEmpty, spec.pgTable)
		}
	}
	if len(nonEmpty) > 0 {
		return fmt.Errorf("target PostgreSQL database is not empty (%d tables contain data, e.g. %s); pass --truncate to wipe target tables first",
			len(nonEmpty), strings.Join(nonEmpty[:min(5, len(nonEmpty))], ", "))
	}
	return nil
}

func (m *Migrator) truncateTarget(ctx context.Context, tx pgx.Tx) error {
	names := make([]string, len(m.specs))
	for i, spec := range m.specs {
		names[i] = `"` + spec.pgTable + `"`
	}
	sqlStmt := fmt.Sprintf("TRUNCATE TABLE %s RESTART IDENTITY CASCADE", strings.Join(names, ", "))
	if _, err := tx.Exec(ctx, sqlStmt); err != nil {
		return fmt.Errorf("truncate target tables: %w", err)
	}
	return nil
}

func (m *Migrator) copyAllTables(ctx context.Context, sqTables map[string]bool) (map[string]int64, int, []attachmentMeta, error) {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("begin postgres transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if m.cfg.Truncate {
		if err := m.truncateTarget(ctx, tx); err != nil {
			return nil, 0, nil, err
		}
	} else {
		if err := m.checkTargetEmpty(ctx, tx); err != nil {
			return nil, 0, nil, err
		}
	}

	// Best-effort replica role to allow self-referencing FKs with forward IDs
	// during bulk COPY; always followed by strict FK verification before commit.
	replicaRoleEnabled := false
	if _, err := tx.Exec(ctx, "SAVEPOINT sp_replica_role"); err == nil {
		if _, err := tx.Exec(ctx, "SET LOCAL session_replication_role = 'replica'"); err == nil {
			_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT sp_replica_role")
			replicaRoleEnabled = true
		} else {
			_, _ = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_replica_role")
			_, _ = tx.Exec(ctx, "RELEASE SAVEPOINT sp_replica_role")
		}
	}

	mctx := &migrateCtx{
		secretKeys: m.cfg.SecretKeys,
	}
	copiedCounts := make(map[string]int64, len(m.specs))

	for _, spec := range m.specs {
		sqTable, ok := resolveSQLiteTable(spec, sqTables)
		if !ok {
			copiedCounts[spec.pgTable] = 0
			continue
		}
		n, err := m.copyTable(ctx, tx, mctx, spec, sqTable, !replicaRoleEnabled)
		if err != nil {
			return nil, 0, nil, fmt.Errorf("migrate table %s (from %s): %w", spec.pgTable, sqTable, err)
		}
		copiedCounts[spec.pgTable] = n
	}

	if replicaRoleEnabled {
		if _, err := tx.Exec(ctx, "SET LOCAL session_replication_role = 'origin'"); err != nil {
			return nil, 0, nil, fmt.Errorf("restore session_replication_role: %w", err)
		}
		if err := m.validateAllForeignKeys(ctx, tx); err != nil {
			return nil, 0, nil, err
		}
	}

	seqReset, err := m.resetAllSequences(ctx, tx)
	if err != nil {
		return nil, 0, nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, nil, fmt.Errorf("commit migration transaction: %w", err)
	}
	return copiedCounts, seqReset, mctx.attachments, nil
}

type deferredSelfRefUpdate struct {
	rowID any
	col   string
	val   any
}

func (m *Migrator) copyTable(ctx context.Context, tx pgx.Tx, mctx *migrateCtx, spec tableSpec, sqTable string, deferSelfRefs bool) (int64, error) {
	sqCols, err := m.listSQLiteColumns(ctx, sqTable)
	if err != nil {
		return 0, err
	}

	var query string
	if spec.customQuery != nil {
		query = spec.customQuery(sqTable, sqCols)
	} else {
		orderClause := ""
		if spec.hasIdentityID {
			idExpr := spec.sqIDExpr
			if idExpr == "" {
				idExpr = "id"
			}
			orderClause = fmt.Sprintf(` ORDER BY "%s" ASC`, idExpr)
		}
		query = fmt.Sprintf(`SELECT * FROM "%s"%s`, sqTable, orderClause)
	}

	rows, err := m.sqDB.QueryContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("query sqlite: %w", err)
	}
	defer func() { _ = rows.Close() }()

	colNames, err := rows.Columns()
	if err != nil {
		return 0, fmt.Errorf("read sqlite columns: %w", err)
	}

	pgColNames := make([]string, len(spec.columns))
	idColIdx := -1
	selfRefIndices := make(map[int]string)
	var selfRefSet map[string]bool
	if deferSelfRefs && len(spec.selfRefFKCols) > 0 {
		selfRefSet = make(map[string]bool, len(spec.selfRefFKCols))
		for _, colName := range spec.selfRefFKCols {
			selfRefSet[colName] = true
		}
	}
	for i, c := range spec.columns {
		pgColNames[i] = c.pgName
		if c.pgName == "id" {
			idColIdx = i
		}
		if selfRefSet[c.pgName] {
			selfRefIndices[i] = c.pgName
		}
	}

	rawVals := make([]any, len(colNames))
	scanPtrs := make([]any, len(colNames))
	for i := range rawVals {
		scanPtrs[i] = &rawVals[i]
	}

	batch := make([][]any, 0, copyBatchSize)
	var deferredUpdates []deferredSelfRefUpdate
	var total int64

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		n, err := tx.CopyFrom(
			ctx,
			pgx.Identifier{spec.pgTable},
			pgColNames,
			pgx.CopyFromRows(batch),
		)
		if err != nil {
			return fmt.Errorf("copy batch into %s: %w", spec.pgTable, err)
		}
		total += n
		batch = batch[:0]
		return nil
	}

	for rows.Next() {
		if err := rows.Scan(scanPtrs...); err != nil {
			return total, fmt.Errorf("scan sqlite row: %w", err)
		}
		rawMap := make(map[string]any, len(colNames))
		for i, name := range colNames {
			rawMap[name] = rawVals[i]
		}

		pgRow := make([]any, len(spec.columns))
		for i, c := range spec.columns {
			val, err := extractColumn(c, rawMap)
			if err != nil {
				return total, fmt.Errorf("column %s.%s: %w", spec.pgTable, c.pgName, err)
			}
			pgRow[i] = val
		}

		if spec.postRow != nil {
			if err := spec.postRow(mctx, rawMap, pgRow); err != nil {
				return total, fmt.Errorf("post-process %s: %w", spec.pgTable, err)
			}
		}

		if idColIdx >= 0 && len(selfRefIndices) > 0 {
			for idx, colName := range selfRefIndices {
				if pgRow[idx] != nil {
					deferredUpdates = append(deferredUpdates, deferredSelfRefUpdate{
						rowID: pgRow[idColIdx],
						col:   colName,
						val:   pgRow[idx],
					})
					pgRow[idx] = nil
				}
			}
		}

		batch = append(batch, pgRow)
		if len(batch) >= copyBatchSize {
			if err := flush(); err != nil {
				return total, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return total, fmt.Errorf("iterate sqlite rows: %w", err)
	}
	if err := flush(); err != nil {
		return total, err
	}
	for _, u := range deferredUpdates {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE "%s" SET "%s" = $1 WHERE id = $2`, spec.pgTable, u.col), u.val, u.rowID); err != nil {
			return total, fmt.Errorf("restore self-ref %s.%s for id=%v: %w", spec.pgTable, u.col, u.rowID, err)
		}
	}
	return total, nil
}

func extractColumn(c colSpec, raw map[string]any) (any, error) {
	if c.kind == kindConst {
		return c.defaultVal, nil
	}
	var src any
	var found bool
	for _, name := range c.sqNames {
		if v, ok := raw[name]; ok {
			src = v
			found = true
			break
		}
	}
	if !found {
		src = nil
	}

	switch c.kind {
	case kindText:
		return asNullableString(src), nil
	case kindTextNonNull:
		fb := ""
		if s, ok := c.defaultVal.(string); ok {
			fb = s
		}
		return asNonNullString(src, fb), nil
	case kindInt64:
		n, ok, err := asInt64(src)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return n, nil
	case kindInt32:
		n, ok, err := asInt32(src)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return n, nil
	case kindFloat64:
		f, ok, err := asFloat64(src)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return f, nil
	case kindBool:
		b, ok, err := parseBool(src)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return b, nil
	case kindTimestamp:
		t, ok, err := parseTimestamp(src)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		return t, nil
	case kindJSONB:
		return parseJSONB(src, ""), nil
	case kindJSONBNonNullObj:
		return parseJSONB(src, "{}"), nil
	case kindJSONBNonNullArr:
		return parseJSONB(src, "[]"), nil
	case kindEnum:
		fb := ""
		if s, ok := c.defaultVal.(string); ok {
			fb = s
		}
		return mapEnum(src, c.enumMap, fb), nil
	default:
		return src, nil
	}
}

func (m *Migrator) validateAllForeignKeys(ctx context.Context, tx pgx.Tx) error {
	type fkDef struct {
		name        string
		childTable  string
		parentTable string
		childCols   []string
		parentCols  []string
	}

	rows, err := tx.Query(ctx, `
		SELECT
			c.conname,
			child.relname,
			parent.relname,
			ARRAY(
				SELECT a.attname
				FROM unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord)
				JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
				ORDER BY k.ord
			),
			ARRAY(
				SELECT a.attname
				FROM unnest(c.confkey) WITH ORDINALITY AS k(attnum, ord)
				JOIN pg_attribute a ON a.attrelid = c.confrelid AND a.attnum = k.attnum
				ORDER BY k.ord
			)
		FROM pg_constraint c
		JOIN pg_class child ON child.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = child.relnamespace
		JOIN pg_class parent ON parent.oid = c.confrelid
		WHERE c.contype = 'f' AND n.nspname = 'public'
		ORDER BY child.relname, c.conname
	`)
	if err != nil {
		return fmt.Errorf("list foreign key constraints: %w", err)
	}

	var fks []fkDef
	for rows.Next() {
		var fk fkDef
		if err := rows.Scan(&fk.name, &fk.childTable, &fk.parentTable, &fk.childCols, &fk.parentCols); err != nil {
			rows.Close()
			return fmt.Errorf("scan foreign key metadata: %w", err)
		}
		fks = append(fks, fk)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate foreign key metadata: %w", err)
	}
	rows.Close()

	for _, fk := range fks {
		var notNullConds []string
		var joinConds []string
		for i := range fk.childCols {
			cc := `"` + fk.childCols[i] + `"`
			pc := `"` + fk.parentCols[i] + `"`
			notNullConds = append(notNullConds, fmt.Sprintf("c.%s IS NOT NULL", cc))
			joinConds = append(joinConds, fmt.Sprintf("p.%s = c.%s", pc, cc))
		}
		q := fmt.Sprintf(
			`SELECT EXISTS(SELECT 1 FROM "%s" c WHERE %s AND NOT EXISTS (SELECT 1 FROM "%s" p WHERE %s))`,
			fk.childTable,
			strings.Join(notNullConds, " AND "),
			fk.parentTable,
			strings.Join(joinConds, " AND "),
		)
		var violated bool
		if err := tx.QueryRow(ctx, q).Scan(&violated); err != nil {
			return fmt.Errorf("validate FK %s (%s -> %s): %w", fk.name, fk.childTable, fk.parentTable, err)
		}
		if violated {
			return fmt.Errorf("foreign key violation detected on %s (%s(%s) -> %s(%s))",
				fk.name, fk.childTable, strings.Join(fk.childCols, ","), fk.parentTable, strings.Join(fk.parentCols, ","))
		}
	}
	return nil
}

func (m *Migrator) resetAllSequences(ctx context.Context, tx pgx.Tx) (int, error) {
	count := 0
	for _, spec := range m.specs {
		if !spec.hasIdentityID {
			continue
		}
		var seqName sql.NullString
		err := tx.QueryRow(ctx, `SELECT pg_get_serial_sequence($1, 'id')`, spec.pgTable).Scan(&seqName)
		if err != nil {
			return count, fmt.Errorf("lookup sequence for %s.id: %w", spec.pgTable, err)
		}
		if !seqName.Valid || seqName.String == "" {
			continue
		}
		var maxID int64
		var hasRows bool
		err = tx.QueryRow(ctx, fmt.Sprintf(
			`SELECT COALESCE(MAX(id), 1), COUNT(*) > 0 FROM "%s"`, spec.pgTable,
		)).Scan(&maxID, &hasRows)
		if err != nil {
			return count, fmt.Errorf("query max id for %s: %w", spec.pgTable, err)
		}
		if _, err := tx.Exec(ctx, `SELECT setval($1, $2, $3)`, seqName.String, maxID, hasRows); err != nil {
			return count, fmt.Errorf("setval %s: %w", seqName.String, err)
		}
		count++
	}
	return count, nil
}

func (m *Migrator) uploadAttachments(ctx context.Context, list []attachmentMeta) (int, int, error) {
	if ensurer, ok := m.cfg.ObjectStore.(interface{ EnsureBucket(context.Context) error }); ok {
		if err := ensurer.EnsureBucket(ctx); err != nil {
			return 0, 0, fmt.Errorf("ensure object store bucket: %w", err)
		}
	}
	uploaded := 0
	missing := 0
	for _, att := range list {
		filePath := filepath.Join(m.cfg.AttachmentsDir, fmt.Sprintf("%d", att.id))
		info, err := os.Stat(filePath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				missing++
				continue
			}
			return uploaded, missing, fmt.Errorf("stat attachment %d: %w", att.id, err)
		}
		if meta, headErr := m.cfg.ObjectStore.Head(ctx, att.objectKey); headErr == nil && meta.SizeBytes == info.Size() {
			uploaded++
			continue
		}
		f, err := os.Open(filePath)
		if err != nil {
			return uploaded, missing, fmt.Errorf("open attachment %d: %w", att.id, err)
		}
		_, putErr := m.cfg.ObjectStore.Put(ctx, att.objectKey, att.contentType, info.Size(), f)
		_ = f.Close()
		if putErr != nil {
			return uploaded, missing, fmt.Errorf("upload attachment %d (%s): %w", att.id, att.objectKey, putErr)
		}
		uploaded++
	}
	return uploaded, missing, nil
}

func (m *Migrator) verifyAllTables(ctx context.Context, sqTables map[string]bool, copied map[string]int64) (Report, error) {
	var rep Report
	rep.Tables = make([]TableReport, 0, len(m.specs))

	for _, spec := range m.specs {
		tr := TableReport{Table: spec.pgTable, OK: true}
		if copied != nil {
			tr.CopiedRows = copied[spec.pgTable]
		}

		sqTable, exists := resolveSQLiteTable(spec, sqTables)
		if exists {
			var countQ string
			if spec.countQuery != nil {
				countQ = spec.countQuery(sqTable)
			} else {
				countQ = fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, sqTable)
			}
			if err := m.sqDB.QueryRowContext(ctx, countQ).Scan(&tr.SQLiteRows); err != nil {
				return rep, fmt.Errorf("verify sqlite count %s: %w", spec.pgTable, err)
			}
			if spec.hasIdentityID {
				var maxQ string
				if spec.maxIDQuery != nil {
					maxQ = spec.maxIDQuery(sqTable)
				} else {
					idExpr := spec.sqIDExpr
					if idExpr == "" {
						idExpr = "id"
					}
					maxQ = fmt.Sprintf(`SELECT COALESCE(MAX("%s"), 0) FROM "%s"`, idExpr, sqTable)
				}
				if err := m.sqDB.QueryRowContext(ctx, maxQ).Scan(&tr.SQLiteMaxID); err != nil {
					return rep, fmt.Errorf("verify sqlite max(id) %s: %w", spec.pgTable, err)
				}
			}
		}

		if err := m.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, spec.pgTable)).Scan(&tr.PGRows); err != nil {
			return rep, fmt.Errorf("verify postgres count %s: %w", spec.pgTable, err)
		}
		if spec.hasIdentityID {
			if err := m.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COALESCE(MAX(id), 0) FROM "%s"`, spec.pgTable)).Scan(&tr.PGMaxID); err != nil {
				return rep, fmt.Errorf("verify postgres max(id) %s: %w", spec.pgTable, err)
			}
		}

		if tr.SQLiteRows != tr.PGRows {
			tr.OK = false
			tr.Error = fmt.Sprintf("row count mismatch: sqlite=%d pg=%d", tr.SQLiteRows, tr.PGRows)
			rep.Mismatches++
		} else if spec.hasIdentityID && tr.SQLiteMaxID != tr.PGMaxID {
			tr.OK = false
			tr.Error = fmt.Sprintf("max(id) mismatch: sqlite=%d pg=%d", tr.SQLiteMaxID, tr.PGMaxID)
			rep.Mismatches++
		}

		if tr.PGRows > 0 {
			rep.TablesMigrated++
		}
		rep.TotalSQLiteRows += tr.SQLiteRows
		rep.TotalPGRows += tr.PGRows
		rep.Tables = append(rep.Tables, tr)
	}

	if rep.Mismatches > 0 {
		return rep, fmt.Errorf("integrity verification failed: %d table(s) mismatched", rep.Mismatches)
	}
	return rep, nil
}
