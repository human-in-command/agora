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
