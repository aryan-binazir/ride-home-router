package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/credentials"
	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/models"
)

type driverRepository struct {
	db     *sql.DB
	cipher *credentials.Cipher
}

const driverColumns = `id, name, address, COALESCE(address_name, ''), lat, lng, vehicle_capacity, created_at, updated_at, deleted_at, COALESCE(geocoded_at, '0001-01-01 UTC'::timestamptz), matched_address, address_match`

func scanDriver(scanner interface{ Scan(dest ...any) error }) (models.Driver, error) {
	var d models.Driver
	err := scanner.Scan(&d.ID, &d.Name, &d.Address, &d.AddressName, &d.Lat, &d.Lng, &d.VehicleCapacity, &d.CreatedAt, &d.UpdatedAt, &d.DeletedAt, &d.GeocodedAt, &d.MatchedAddress, &d.AddressMatch)
	return d, err
}

func (r *driverRepository) List(ctx context.Context, search string) ([]models.Driver, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+driverColumns+`
		FROM drivers
		WHERE deleted_at IS NULL AND `+rosterSearchPredicate+`
		ORDER BY name`, search)
	if err != nil {
		return nil, fmt.Errorf("failed to query drivers: %w", err)
	}
	return collectDrivers(rows)
}

func (r *driverRepository) ListDeleted(ctx context.Context) ([]models.Driver, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+driverColumns+`
		FROM drivers
		WHERE deleted_at IS NOT NULL
		ORDER BY deleted_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("failed to query deleted drivers: %w", err)
	}
	return collectDrivers(rows)
}

func (r *driverRepository) GetByID(ctx context.Context, id int64) (*models.Driver, error) {
	d, err := scanDriver(r.db.QueryRowContext(ctx, `SELECT `+driverColumns+` FROM drivers WHERE id = $1 AND deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, database.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get driver: %w", err)
	}
	return &d, nil
}

func (r *driverRepository) GetByIDs(ctx context.Context, ids []int64) ([]models.Driver, error) {
	if len(ids) == 0 {
		return []models.Driver{}, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+driverColumns+` FROM drivers WHERE id = ANY($1) AND deleted_at IS NULL`, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to query drivers by IDs: %w", err)
	}
	return collectDrivers(rows)
}

func collectDrivers(rows *sql.Rows) ([]models.Driver, error) {
	defer func() { _ = rows.Close() }()
	var drivers []models.Driver
	for rows.Next() {
		d, err := scanDriver(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan driver: %w", err)
		}
		drivers = append(drivers, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating drivers: %w", err)
	}
	return drivers, nil
}

const insertDriver = `
	INSERT INTO drivers (name, address, address_name, lat, lng, vehicle_capacity, created_at, updated_at, geocoded_at, matched_address, address_match)
	VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9, $10, $11)
	RETURNING id`

func (r *driverRepository) writes() rosterWriteCore[models.Driver] {
	return rosterWriteCore[models.Driver]{
		db:    r.db,
		noun:  "driver",
		table: "drivers",
		seal: func(ctx context.Context, tx *sql.Tx, id int64, inserted bool) error {
			return syncRosterPrivate(ctx, tx, r.cipher, driverPrivate, id, inserted)
		},
		labels: driverLabels,
		key: func(d *models.Driver) string {
			return models.RosterKey(d.Name, d.Address)
		},
		insert: func(ctx context.Context, tx *sql.Tx, d *models.Driver, now time.Time) (int64, error) {
			var id int64
			if d.GeocodedAt.IsZero() {
				d.GeocodedAt = now
			}
			capacity := d.VehicleCapacity
			if capacity == 0 {
				capacity = models.DefaultVehicleCapacity
			}
			err := tx.QueryRowContext(ctx, insertDriver,
				d.Name, d.Address, d.AddressName, d.Lat, d.Lng, capacity, now, now, d.GeocodedAt, d.MatchedAddress, addressMatchOrVerified(d.AddressMatch),
			).Scan(&id)
			if err == nil {
				d.VehicleCapacity = capacity
			}
			return id, err
		},
		updateRow: func(ctx context.Context, tx *sql.Tx, d *models.Driver, now time.Time) (sql.Result, error) {
			return tx.ExecContext(ctx, `
				UPDATE drivers
				SET name = $1, address = $2, address_name = NULLIF($3, ''), lat = $4, lng = $5, vehicle_capacity = $6, updated_at = $7, geocoded_at = $9,
				    matched_address = $10, address_match = $11
				WHERE id = $8 AND deleted_at IS NULL`,
				d.Name, d.Address, d.AddressName, d.Lat, d.Lng, d.VehicleCapacity, now, d.ID, d.GeocodedAt, d.MatchedAddress, addressMatchOrVerified(d.AddressMatch))
		},
		importUpdate: func(ctx context.Context, tx *sql.Tx, id int64, d *models.Driver, now time.Time) (sql.Result, error) {
			return tx.ExecContext(ctx, `
				UPDATE drivers
				SET address_name = COALESCE(NULLIF($1, ''), address_name),
				    vehicle_capacity = CASE WHEN $2 > 0 THEN $2 ELSE vehicle_capacity END,
				    updated_at = $3, matched_address = $5, address_match = $6
				WHERE id = $4 AND deleted_at IS NULL`,
				d.AddressName, d.VehicleCapacity, now, id, d.MatchedAddress, addressMatchOrVerified(d.AddressMatch))
		},
		fields: func(d *models.Driver) rosterFields {
			return rosterFields{id: &d.ID, createdAt: &d.CreatedAt, updatedAt: &d.UpdatedAt}
		},
	}
}

func (r *driverRepository) Create(ctx context.Context, d *models.Driver) (*models.Driver, error) {
	return r.CreateWithLabels(ctx, d, nil)
}

func (r *driverRepository) UpsertBatch(ctx context.Context, drivers []*models.Driver) (database.BatchUpsertResult, error) {
	return r.writes().upsertBatch(ctx, drivers)
}

func (r *driverRepository) CreateWithLabels(ctx context.Context, d *models.Driver, labelIDs []int64) (*models.Driver, error) {
	return r.writes().createWithLabels(ctx, d, labelIDs, false)
}

func (r *driverRepository) CreateManualWithLabels(ctx context.Context, d *models.Driver, labelIDs []int64) (*models.Driver, error) {
	return r.writes().createWithLabels(ctx, d, labelIDs, true)
}

func (r *driverRepository) Update(ctx context.Context, d *models.Driver) (*models.Driver, error) {
	return r.writes().updateWithLabels(ctx, d, nil, false)
}

func (r *driverRepository) UpdateWithLabels(ctx context.Context, d *models.Driver, labelIDs []int64) (*models.Driver, error) {
	return r.writes().updateWithLabels(ctx, d, labelIDs, true)
}

func (r *driverRepository) Delete(ctx context.Context, id int64) error {
	return r.writes().delete(ctx, id)
}

func (r *driverRepository) Restore(ctx context.Context, id int64) error {
	return r.writes().restore(ctx, id)
}

func (r *driverRepository) UpdateCoordinates(ctx context.Context, id int64, address string, coords models.Coordinates, geocodedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin coordinates transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE drivers SET lat = $1, lng = $2, geocoded_at = $3 WHERE id = $4 AND address = $5 AND deleted_at IS NULL`, coords.Lat, coords.Lng, geocodedAt, id, address)
	if err != nil {
		return fmt.Errorf("failed to update coordinates: %w", err)
	}
	if err := rowsAffectedOrNotFound(result); err != nil {
		return err
	}
	if err := syncRosterPrivate(ctx, tx, r.cipher, driverPrivate, id, false); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit coordinates: %w", err)
	}
	return nil
}
