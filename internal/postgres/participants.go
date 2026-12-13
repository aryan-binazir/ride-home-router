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

type participantRepository struct {
	db     *sql.DB
	cipher *credentials.Cipher
}

const participantColumns = `id, name, address, COALESCE(address_name, ''), lat, lng, created_at, updated_at, deleted_at, COALESCE(geocoded_at, '0001-01-01 UTC'::timestamptz), matched_address, address_match`

func scanParticipant(scanner interface{ Scan(dest ...any) error }) (models.Participant, error) {
	var p models.Participant
	err := scanner.Scan(&p.ID, &p.Name, &p.Address, &p.AddressName, &p.Lat, &p.Lng, &p.CreatedAt, &p.UpdatedAt, &p.DeletedAt, &p.GeocodedAt, &p.MatchedAddress, &p.AddressMatch)
	return p, err
}

func (r *participantRepository) List(ctx context.Context, search string) ([]models.Participant, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+participantColumns+`
		FROM participants
		WHERE deleted_at IS NULL AND `+rosterSearchPredicate+`
		ORDER BY name`, search)
	if err != nil {
		return nil, fmt.Errorf("failed to query participants: %w", err)
	}
	return collectParticipants(rows)
}

func (r *participantRepository) ListPage(ctx context.Context, search string, labelIDs []int64, limit, offset int) ([]models.Participant, int, error) {
	return listRosterPage(ctx, r.db, participantLabels, participantColumns, scanParticipant, search, labelIDs, limit, offset)
}

func (r *participantRepository) ListIDs(ctx context.Context, search string, labelIDs []int64) ([]int64, error) {
	return listRosterIDs(ctx, r.db, participantLabels, search, labelIDs)
}

func (r *participantRepository) ListDeleted(ctx context.Context) ([]models.Participant, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+participantColumns+`
		FROM participants
		WHERE deleted_at IS NOT NULL
		ORDER BY deleted_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("failed to query deleted participants: %w", err)
	}
	return collectParticipants(rows)
}

func (r *participantRepository) GetByID(ctx context.Context, id int64) (*models.Participant, error) {
	p, err := scanParticipant(r.db.QueryRowContext(ctx, `SELECT `+participantColumns+` FROM participants WHERE id = $1 AND deleted_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, database.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get participant: %w", err)
	}
	return &p, nil
}

func (r *participantRepository) GetByIDs(ctx context.Context, ids []int64) ([]models.Participant, error) {
	if len(ids) == 0 {
		return []models.Participant{}, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+participantColumns+` FROM participants WHERE id = ANY($1) AND deleted_at IS NULL`, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to query participants by IDs: %w", err)
	}
	return collectParticipants(rows)
}

func collectParticipants(rows *sql.Rows) ([]models.Participant, error) {
	defer func() { _ = rows.Close() }()
	var participants []models.Participant
	for rows.Next() {
		p, err := scanParticipant(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan participant: %w", err)
		}
		participants = append(participants, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating participants: %w", err)
	}
	return participants, nil
}

const insertParticipant = `
	INSERT INTO participants (name, address, address_name, lat, lng, created_at, updated_at, geocoded_at, matched_address, address_match, private_enc)
	VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9, $10, $11)
	RETURNING id`

func (r *participantRepository) writes() rosterWriteCore[models.Participant] {
	return rosterWriteCore[models.Participant]{
		db:     r.db,
		noun:   "participant",
		table:  "participants",
		cipher: r.cipher,
		sealed: participantPrivate,
		labels: participantLabels,
		key: func(p *models.Participant) string {
			return models.RosterKey(p.Name, p.Address)
		},
		insert: func(ctx context.Context, tx *sql.Tx, p *models.Participant, now time.Time) (int64, error) {
			var id int64
			if p.GeocodedAt.IsZero() {
				p.GeocodedAt = now
			}
			sealed, err := r.seal(p)
			if err != nil {
				return 0, err
			}
			err = tx.QueryRowContext(ctx, insertParticipant,
				p.Name, p.Address, p.AddressName, p.Lat, p.Lng, now, now, p.GeocodedAt, p.MatchedAddress, addressMatchOrVerified(p.AddressMatch), sealed,
			).Scan(&id)
			return id, err
		},
		updateRow: func(ctx context.Context, tx *sql.Tx, p *models.Participant, now time.Time) (sql.Result, error) {
			sealed, err := r.seal(p)
			if err != nil {
				return nil, err
			}
			return tx.ExecContext(ctx, `
				UPDATE participants
				SET name = $1, address = $2, address_name = NULLIF($3, ''), lat = $4, lng = $5, updated_at = $6, geocoded_at = $8,
				    matched_address = $9, address_match = $10, private_enc = $11
				WHERE id = $7 AND deleted_at IS NULL`,
				p.Name, p.Address, p.AddressName, p.Lat, p.Lng, now, p.ID, p.GeocodedAt, p.MatchedAddress, addressMatchOrVerified(p.AddressMatch), sealed)
		},
		importUpdate: func(ctx context.Context, tx *sql.Tx, id int64, p *models.Participant, now time.Time) (rosterPrivate, bool, error) {
			return scanRosterPrivate(tx.QueryRowContext(ctx, `
				UPDATE participants
				SET address_name = COALESCE(NULLIF($1, ''), address_name), updated_at = $2,
				    matched_address = $4, address_match = $5, private_enc = NULL
				WHERE id = $3 AND deleted_at IS NULL
				RETURNING `+rosterPrivateColumns,
				p.AddressName, now, id, p.MatchedAddress, addressMatchOrVerified(p.AddressMatch)))
		},
		fields: func(p *models.Participant) rosterFields {
			return rosterFields{id: &p.ID, createdAt: &p.CreatedAt, updatedAt: &p.UpdatedAt}
		},
	}
}

// seal is the private_enc for a statement that stores p's home location unchanged.
func (r *participantRepository) seal(p *models.Participant) (sql.NullString, error) {
	return sealRosterValue(r.cipher, participantPrivate.purpose, rosterPrivate{
		Address: p.Address, AddressName: p.AddressName, MatchedAddress: p.MatchedAddress, Lat: p.Lat, Lng: p.Lng,
	})
}

func (r *participantRepository) Create(ctx context.Context, p *models.Participant) (*models.Participant, error) {
	return r.CreateWithLabels(ctx, p, nil)
}

func (r *participantRepository) UpsertBatch(ctx context.Context, participants []*models.Participant) (database.BatchUpsertResult, error) {
	return r.writes().upsertBatch(ctx, participants)
}

func (r *participantRepository) CreateWithLabels(ctx context.Context, p *models.Participant, labelIDs []int64) (*models.Participant, error) {
	return r.writes().createWithLabels(ctx, p, labelIDs, false)
}

func (r *participantRepository) CreateManualWithLabels(ctx context.Context, p *models.Participant, labelIDs []int64) (*models.Participant, error) {
	return r.writes().createWithLabels(ctx, p, labelIDs, true)
}

func (r *participantRepository) Update(ctx context.Context, p *models.Participant) (*models.Participant, error) {
	return r.writes().updateWithLabels(ctx, p, nil, false)
}

func (r *participantRepository) UpdateWithLabels(ctx context.Context, p *models.Participant, labelIDs []int64) (*models.Participant, error) {
	return r.writes().updateWithLabels(ctx, p, labelIDs, true)
}

func (r *participantRepository) Delete(ctx context.Context, id int64) error {
	return r.writes().delete(ctx, id)
}

func (r *participantRepository) Restore(ctx context.Context, id int64) error {
	return r.writes().restore(ctx, id)
}

func (r *participantRepository) UpdateCoordinates(ctx context.Context, id int64, address string, coords models.Coordinates, geocodedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin coordinates transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	private, updated, err := scanRosterPrivate(tx.QueryRowContext(ctx, `
		UPDATE participants SET lat = $1, lng = $2, geocoded_at = $3, private_enc = NULL
		WHERE id = $4 AND address = $5 AND deleted_at IS NULL
		RETURNING `+rosterPrivateColumns, coords.Lat, coords.Lng, geocodedAt, id, address))
	if err != nil {
		return fmt.Errorf("failed to update coordinates: %w", err)
	}
	if !updated {
		return database.ErrNotFound
	}
	if err := storeSealedRoster(ctx, tx, r.cipher, participantPrivate, map[int64]rosterPrivate{id: private}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit coordinates: %w", err)
	}
	return nil
}
