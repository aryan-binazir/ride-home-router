package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
)

type routeCalculationRepository struct{ db *sql.DB }

func (s *Store) RouteCalculations() database.RouteCalculationRepository {
	return &routeCalculationRepository{db: s.db}
}

func (r *routeCalculationRepository) Record(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO route_calculations DEFAULT VALUES`)
	return err
}

func (r *routeCalculationRepository) List(ctx context.Context, before time.Time, days int) ([]time.Time, error) {
	// Page by local date so even a busy day always has an accurate count.
	rows, err := r.db.QueryContext(ctx, `
		SELECT calculated_at FROM (
			SELECT calculated_at, dense_rank() OVER (
				ORDER BY (calculated_at AT TIME ZONE $2)::date DESC
			) AS day_number
			FROM route_calculations WHERE calculated_at < $1
		) activity WHERE day_number <= $3
		ORDER BY calculated_at DESC`, before, before.Location().String(), days)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var times []time.Time
	for rows.Next() {
		var at time.Time
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		times = append(times, at.In(before.Location()))
	}
	return times, rows.Err()
}
