package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type deferredSelfRefUpdate struct {
	rowID any
	col   string
	val   any
}

// copyLayout holds the column positions a table copy needs.
type copyLayout struct {
	pgColNames     []string
	idColIdx       int
	selfRefIndices map[int]string
}

func newCopyLayout(spec tableSpec, deferSelfRefs bool) copyLayout {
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
	return copyLayout{pgColNames: pgColNames, idColIdx: idColIdx, selfRefIndices: selfRefIndices}
}

// deferSelfRefs clears the self-referencing columns of row and returns the
// updates that restore them once the whole table is copied.
func (l copyLayout) deferSelfRefs(row []any) []deferredSelfRefUpdate {
	if l.idColIdx < 0 || len(l.selfRefIndices) == 0 {
		return nil
	}
	var updates []deferredSelfRefUpdate
	for idx, colName := range l.selfRefIndices {
		if row[idx] != nil {
			updates = append(updates, deferredSelfRefUpdate{
				rowID: row[l.idColIdx],
				col:   colName,
				val:   row[idx],
			})
			row[idx] = nil
		}
	}
	return updates
}

// sqliteSelectQuery returns the query reading the legacy rows of one table.
func sqliteSelectQuery(spec tableSpec, sqTable string, sqCols map[string]bool) string {
	if spec.customQuery != nil {
		return spec.customQuery(sqTable, sqCols)
	}
	orderClause := ""
	if spec.hasIdentityID {
		idExpr := spec.sqIDExpr
		if idExpr == "" {
			idExpr = "id"
		}
		orderClause = fmt.Sprintf(` ORDER BY "%s" ASC`, idExpr)
	}
	return fmt.Sprintf(`SELECT * FROM "%s"%s`, sqTable, orderClause)
}

// convertSQLiteRow turns one scanned SQLite row into its PostgreSQL row.
func convertSQLiteRow(mctx *migrateCtx, spec tableSpec, colNames []string, rawVals []any) ([]any, error) {
	rawMap := make(map[string]any, len(colNames))
	for i, name := range colNames {
		rawMap[name] = rawVals[i]
	}

	pgRow := make([]any, len(spec.columns))
	for i, c := range spec.columns {
		val, err := extractColumn(c, rawMap)
		if err != nil {
			return nil, fmt.Errorf("column %s.%s: %w", spec.pgTable, c.pgName, err)
		}
		pgRow[i] = val
	}

	if spec.postRow != nil {
		if err := spec.postRow(mctx, rawMap, pgRow); err != nil {
			return nil, fmt.Errorf("post-process %s: %w", spec.pgTable, err)
		}
	}
	return pgRow, nil
}

// tableCopier batches converted rows into COPY calls for one table.
type tableCopier struct {
	tx         pgx.Tx
	table      string
	pgColNames []string
	batch      [][]any
	deferred   []deferredSelfRefUpdate
	total      int64
}

func (c *tableCopier) flush(ctx context.Context) error {
	if len(c.batch) == 0 {
		return nil
	}
	n, err := c.tx.CopyFrom(
		ctx,
		pgx.Identifier{c.table},
		c.pgColNames,
		pgx.CopyFromRows(c.batch),
	)
	if err != nil {
		return fmt.Errorf("copy batch into %s: %w", c.table, err)
	}
	c.total += n
	c.batch = c.batch[:0]
	return nil
}

func (c *tableCopier) add(ctx context.Context, row []any) error {
	c.batch = append(c.batch, row)
	if len(c.batch) >= copyBatchSize {
		return c.flush(ctx)
	}
	return nil
}

func (c *tableCopier) restoreSelfRefs(ctx context.Context) error {
	for _, u := range c.deferred {
		if _, err := c.tx.Exec(ctx, fmt.Sprintf(`UPDATE "%s" SET "%s" = $1 WHERE id = $2`, c.table, u.col), u.val, u.rowID); err != nil {
			return fmt.Errorf("restore self-ref %s.%s for id=%v: %w", c.table, u.col, u.rowID, err)
		}
	}
	return nil
}

func (m *Migrator) copyTable(ctx context.Context, tx pgx.Tx, mctx *migrateCtx, spec tableSpec, sqTable string, deferSelfRefs bool) (int64, error) {
	sqCols, err := m.listSQLiteColumns(ctx, sqTable)
	if err != nil {
		return 0, err
	}

	rows, err := m.sqDB.QueryContext(ctx, sqliteSelectQuery(spec, sqTable, sqCols))
	if err != nil {
		return 0, fmt.Errorf("query sqlite: %w", err)
	}
	defer func() { _ = rows.Close() }()

	colNames, err := rows.Columns()
	if err != nil {
		return 0, fmt.Errorf("read sqlite columns: %w", err)
	}

	layout := newCopyLayout(spec, deferSelfRefs)
	rawVals := make([]any, len(colNames))
	scanPtrs := make([]any, len(colNames))
	for i := range rawVals {
		scanPtrs[i] = &rawVals[i]
	}

	cp := &tableCopier{
		tx:         tx,
		table:      spec.pgTable,
		pgColNames: layout.pgColNames,
		batch:      make([][]any, 0, copyBatchSize),
	}
	for rows.Next() {
		if err := rows.Scan(scanPtrs...); err != nil {
			return cp.total, fmt.Errorf("scan sqlite row: %w", err)
		}
		pgRow, err := convertSQLiteRow(mctx, spec, colNames, rawVals)
		if err != nil {
			return cp.total, err
		}
		cp.deferred = append(cp.deferred, layout.deferSelfRefs(pgRow)...)
		if err := cp.add(ctx, pgRow); err != nil {
			return cp.total, err
		}
	}
	if err := rows.Err(); err != nil {
		return cp.total, fmt.Errorf("iterate sqlite rows: %w", err)
	}
	if err := cp.flush(ctx); err != nil {
		return cp.total, err
	}
	if err := cp.restoreSelfRefs(ctx); err != nil {
		return cp.total, err
	}
	return cp.total, nil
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
