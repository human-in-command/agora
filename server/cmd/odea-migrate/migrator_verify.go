package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
)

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

		if sqTable, exists := resolveSQLiteTable(spec, sqTables); exists {
			if err := m.readSQLiteTableStats(ctx, spec, sqTable, &tr); err != nil {
				return rep, err
			}
		}
		if err := m.readPostgresTableStats(ctx, spec, &tr); err != nil {
			return rep, err
		}

		if markTableMismatch(spec, &tr) {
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

// readSQLiteTableStats fills the legacy row count and max id of one table.
func (m *Migrator) readSQLiteTableStats(ctx context.Context, spec tableSpec, sqTable string, tr *TableReport) error {
	var countQ string
	if spec.countQuery != nil {
		countQ = spec.countQuery(sqTable)
	} else {
		countQ = fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, sqTable)
	}
	if err := m.sqDB.QueryRowContext(ctx, countQ).Scan(&tr.SQLiteRows); err != nil {
		return fmt.Errorf("verify sqlite count %s: %w", spec.pgTable, err)
	}
	if !spec.hasIdentityID {
		return nil
	}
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
		return fmt.Errorf("verify sqlite max(id) %s: %w", spec.pgTable, err)
	}
	return nil
}

// readPostgresTableStats fills the migrated row count and max id of one table.
func (m *Migrator) readPostgresTableStats(ctx context.Context, spec tableSpec, tr *TableReport) error {
	if err := m.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, spec.pgTable)).Scan(&tr.PGRows); err != nil {
		return fmt.Errorf("verify postgres count %s: %w", spec.pgTable, err)
	}
	if spec.hasIdentityID {
		if err := m.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COALESCE(MAX(id), 0) FROM "%s"`, spec.pgTable)).Scan(&tr.PGMaxID); err != nil {
			return fmt.Errorf("verify postgres max(id) %s: %w", spec.pgTable, err)
		}
	}
	return nil
}

// markTableMismatch flags tr when the two sides disagree and reports it.
func markTableMismatch(spec tableSpec, tr *TableReport) bool {
	if tr.SQLiteRows != tr.PGRows {
		tr.OK = false
		tr.Error = fmt.Sprintf("row count mismatch: sqlite=%d pg=%d", tr.SQLiteRows, tr.PGRows)
		return true
	}
	if spec.hasIdentityID && tr.SQLiteMaxID != tr.PGMaxID {
		tr.OK = false
		tr.Error = fmt.Sprintf("max(id) mismatch: sqlite=%d pg=%d", tr.SQLiteMaxID, tr.PGMaxID)
		return true
	}
	return false
}
