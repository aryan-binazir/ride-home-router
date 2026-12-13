package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/aryan-binazir/ride-home-router/internal/credentials"
)

// rosterPrivate is the home location sealed into private_enc. This release still reads the plaintext columns:
// the sealed copy becomes authoritative only after every replica writes it and the backfill has reconciled it.
type rosterPrivate struct {
	Address        string  `json:"address"`
	AddressName    string  `json:"address_name"`
	MatchedAddress string  `json:"matched_address"`
	Lat            float64 `json:"lat"`
	Lng            float64 `json:"lng"`
}

// rosterPrivateTable holds one roster table's sealing queries as literals, so no SQL is assembled at run time.
type rosterPrivateTable struct {
	name, purpose                string
	store, storeBatch, readBatch string
}

const rosterPrivateColumns = `address, COALESCE(address_name, ''), matched_address, lat, lng`

var (
	participantPrivate = rosterPrivateTable{
		name: "participants", purpose: "participant_private",
		store:      `UPDATE participants SET private_enc = $1 WHERE id = $2`,
		storeBatch: `UPDATE participants AS t SET private_enc = v.enc FROM unnest($1::bigint[], $2::text[]) AS v(id, enc) WHERE t.id = v.id`,
		readBatch:  `SELECT id, ` + rosterPrivateColumns + `, private_enc FROM participants WHERE id > $1 ORDER BY id LIMIT $2 FOR UPDATE`,
	}
	driverPrivate = rosterPrivateTable{
		name: "drivers", purpose: "driver_private",
		store:      `UPDATE drivers SET private_enc = $1 WHERE id = $2`,
		storeBatch: `UPDATE drivers AS t SET private_enc = v.enc FROM unnest($1::bigint[], $2::text[]) AS v(id, enc) WHERE t.id = v.id`,
		readBatch:  `SELECT id, ` + rosterPrivateColumns + `, private_enc FROM drivers WHERE id > $1 ORDER BY id LIMIT $2 FOR UPDATE`,
	}
)

// ConfigureDataEncryption leaves roster data unsealed when no key is set.
func (s *Store) ConfigureDataEncryption(encodedKey, previousKey string) error {
	if encodedKey == "" {
		if previousKey != "" {
			return errors.New("previous data encryption key requires a data encryption key")
		}
		s.dataCipher, s.dataPrimaryCipher = nil, nil
		return nil
	}
	c, err := credentials.New(encodedKey, previousKey)
	if err != nil {
		return errors.New("data encryption keys must be base64-encoded 32-byte keys")
	}
	primary, err := credentials.New(encodedKey, "")
	if err != nil {
		return err
	}
	s.dataCipher, s.dataPrimaryCipher = c, primary
	return nil
}

// sealRosterValue is the private_enc a statement writes alongside exactly this plaintext. Without a key it is
// NULL, so a replica that cannot seal never leaves a stale sealed copy behind.
func sealRosterValue(cipher *credentials.Cipher, purpose string, private rosterPrivate) (sql.NullString, error) {
	if cipher == nil {
		return sql.NullString{}, nil
	}
	envelope, err := sealRosterPrivate(cipher, purpose, private)
	return sql.NullString{String: envelope, Valid: err == nil}, err
}

// scanRosterPrivate reads rosterPrivateColumns as an UPDATE ... RETURNING left them. Statements that keep a
// column's existing value cannot be sealed from their arguments, so they clear private_enc, return what the row
// now holds, and leave storeSealedRoster to seal it. updated is false when the statement matched no row.
func scanRosterPrivate(row *sql.Row) (private rosterPrivate, updated bool, err error) {
	err = row.Scan(&private.Address, &private.AddressName, &private.MatchedAddress, &private.Lat, &private.Lng)
	if errors.Is(err, sql.ErrNoRows) {
		return rosterPrivate{}, false, nil
	}
	return private, err == nil, err
}

// storeSealedRoster seals the rows scanRosterPrivate returned, keyed by ID so a row updated twice is sealed once,
// from its final plaintext. The caller's transaction already holds every row lock this takes.
func storeSealedRoster(ctx context.Context, tx *sql.Tx, cipher *credentials.Cipher, table rosterPrivateTable, rows map[int64]rosterPrivate) error {
	if cipher == nil || len(rows) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(rows))
	envelopes := make([]string, 0, len(rows))
	for id, private := range rows {
		envelope, err := sealRosterPrivate(cipher, table.purpose, private)
		if err != nil {
			return fmt.Errorf("%s %d: %w", table.name, id, err)
		}
		ids = append(ids, id)
		envelopes = append(envelopes, envelope)
	}
	if _, err := tx.ExecContext(ctx, table.storeBatch, ids, envelopes); err != nil {
		return fmt.Errorf("failed to store sealed %s data: %w", table.name, err)
	}
	return nil
}

func sealRosterPrivate(cipher *credentials.Cipher, purpose string, private rosterPrivate) (string, error) {
	plaintext, err := json.Marshal(private)
	if err != nil {
		return "", fmt.Errorf("failed to encode roster data to seal: %w", err)
	}
	return cipher.Seal(string(plaintext), purpose)
}

type EncryptRosterResult struct {
	// Sealed counts rows whose sealed copy was missing or no longer matched the plaintext.
	Sealed int
	// Current counts rows whose sealed copy already matched.
	Current int
}

// EncryptRoster seals every participant and driver, archived ones included. It is safe to rerun: replicas that
// predate the sealed column edit plaintext only, and a rerun brings their rows back in line.
func (s *Store) EncryptRoster(ctx context.Context) (EncryptRosterResult, error) {
	var result EncryptRosterResult
	if s.dataCipher == nil {
		return result, errors.New("data encryption key is not configured")
	}
	for _, table := range []rosterPrivateTable{participantPrivate, driverPrivate} {
		for after := int64(math.MinInt64); ; {
			last, done, err := s.encryptRosterBatch(ctx, table, after, &result)
			if err != nil {
				return result, err
			}
			if done {
				break
			}
			after = last
		}
	}
	return result, nil
}

const encryptRosterBatchSize = 200

type unsealedRosterRow struct {
	id      int64
	private rosterPrivate
}

func (s *Store) encryptRosterBatch(ctx context.Context, table rosterPrivateTable, after int64, result *EncryptRosterResult) (last int64, done bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Roster writers lock rows in their own order; taking their table lock first keeps the ascending row locks
	// below from deadlocking with an import.
	if err := serializeRosterWrites(ctx, tx, table.name); err != nil {
		return 0, false, err
	}
	stale, count, last, err := s.staleRosterRows(ctx, tx, table, after)
	if err != nil {
		return 0, false, err
	}
	for _, row := range stale {
		envelope, err := sealRosterPrivate(s.dataCipher, table.purpose, row.private)
		if err != nil {
			return 0, false, fmt.Errorf("%s %d: %w", table.name, row.id, err)
		}
		if _, err := tx.ExecContext(ctx, table.store, envelope, row.id); err != nil {
			return 0, false, fmt.Errorf("failed to store sealed %s data: %w", table.name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	result.Sealed += len(stale)
	result.Current += count - len(stale)
	return last, count < encryptRosterBatchSize, nil
}

func (s *Store) staleRosterRows(ctx context.Context, tx *sql.Tx, table rosterPrivateTable, after int64) (stale []unsealedRosterRow, count int, last int64, err error) {
	rows, err := tx.QueryContext(ctx, table.readBatch, after, encryptRosterBatchSize)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("failed to read %s to seal: %w", table.name, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row unsealedRosterRow
		var envelope sql.NullString
		if err := rows.Scan(&row.id, &row.private.Address, &row.private.AddressName, &row.private.MatchedAddress, &row.private.Lat, &row.private.Lng, &envelope); err != nil {
			return nil, 0, 0, fmt.Errorf("failed to scan %s to seal: %w", table.name, err)
		}
		count++
		last = row.id
		if !envelope.Valid || !s.sealedCopyMatches(envelope.String, table.purpose, row.private) {
			stale = append(stale, row)
		}
	}
	return stale, count, last, rows.Err()
}

func (s *Store) sealedCopyMatches(envelope, purpose string, want rosterPrivate) bool {
	plaintext, err := s.dataPrimaryCipher.Open(envelope, purpose)
	if err != nil {
		return false
	}
	var got rosterPrivate
	return json.Unmarshal([]byte(plaintext), &got) == nil && got == want
}
