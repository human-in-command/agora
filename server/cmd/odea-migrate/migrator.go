package main

import (
	"context"
	"database/sql"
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

// Report is the structured summary emitted by odea-migrate.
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
		return nil, fmt.Errorf("postgres DSN is required (use --postgres or ODEA_DATABASE_URL)")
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
