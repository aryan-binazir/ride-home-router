package postgres

import (
	"context"
	"database/sql"
	"fmt"
)

const rosterSearchPredicate = `($1 = '' OR concat_ws(' ', name, address_name, address) ILIKE '%' || $1 || '%')`

// rosterMatch selects live rows matching search $1 that carry any label in $2; an empty $2 matches every row.
func rosterMatch(m membershipTable) (ownerTable, where string) {
	table, ownerColumn, ownerTable := m.identifiers()
	return ownerTable, fmt.Sprintf(`deleted_at IS NULL AND %s
		AND (COALESCE(cardinality($2::bigint[]), 0) = 0 OR EXISTS (
			SELECT 1 FROM %s membership
			WHERE membership.%s = %s.id AND membership.label_id = ANY($2::bigint[])))`,
		rosterSearchPredicate, table, ownerColumn, ownerTable)
}

type countedRows struct {
	rows  *sql.Rows
	total *int
}

func (c countedRows) Scan(dest ...any) error {
	return c.rows.Scan(append(dest, c.total)...)
}

func listRosterPage[T any](
	ctx context.Context, db *sql.DB, m membershipTable, columns string, scan func(interface{ Scan(dest ...any) error }) (T, error),
	search string, labelIDs []int64, limit, offset int,
) ([]T, int, error) {
	ownerTable, where := rosterMatch(m)
	read := func(offset int) ([]T, int, error) {
		rows, err := db.QueryContext(ctx, fmt.Sprintf(`
			SELECT %s, COUNT(*) OVER()
			FROM %s
			WHERE %s
			ORDER BY name, id
			LIMIT $3 OFFSET $4`, columns, ownerTable, where), search, labelIDs, limit, offset)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to query %s page: %w", ownerTable, err)
		}
		defer func() { _ = rows.Close() }()
		var page []T
		var total int
		for rows.Next() {
			row, err := scan(countedRows{rows: rows, total: &total})
			if err != nil {
				return nil, 0, fmt.Errorf("failed to scan %s page: %w", ownerTable, err)
			}
			page = append(page, row)
		}
		if err := rows.Err(); err != nil {
			return nil, 0, fmt.Errorf("error iterating %s page: %w", ownerTable, err)
		}
		return page, total, nil
	}

	offset = max(0, offset)
	page, total, err := read(offset)
	if err != nil || len(page) > 0 || offset == 0 {
		return page, total, err
	}
	// No row carried the window count, so the offset is past the end.
	if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s`, ownerTable, where), search, labelIDs).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count %s: %w", ownerTable, err)
	}
	if total == 0 {
		return nil, 0, nil
	}
	page, _, err = read((total - 1) / limit * limit)
	return page, total, err
}

func listRosterIDs(ctx context.Context, db *sql.DB, m membershipTable, search string, labelIDs []int64) ([]int64, error) {
	ownerTable, where := rosterMatch(m)
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`SELECT id FROM %s WHERE %s`, ownerTable, where), search, labelIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to query %s IDs: %w", ownerTable, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan %s ID: %w", ownerTable, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating %s IDs: %w", ownerTable, err)
	}
	return ids, nil
}
