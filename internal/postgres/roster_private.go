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
	name, purpose                 string
	read, store, clear, readBatch string
}

const rosterPrivateColumns = `address, COALESCE(address_name, ''), matched_address, lat, lng`

var (
	participantPrivate = rosterPrivateTable{
		name: "participants", purpose: "participant_private",
		read:      `SELECT ` + rosterPrivateColumns + ` FROM participants WHERE id = $1`,
		store:     `UPDATE participants SET private_enc = $1 WHERE id = $2`,
		clear:     `UPDATE participants SET private_enc = NULL WHERE id = $1 AND private_enc IS NOT NULL`,
		readBatch: `SELECT id, ` + rosterPrivateColumns + `, private_enc FROM participants WHERE id > $1 ORDER BY id LIMIT $2 FOR UPDATE`,
	}
	driverPrivate = rosterPrivateTable{
		name: "drivers", purpose: "driver_private",
		read:      `SELECT ` + rosterPrivateColumns + ` FROM drivers WHERE id = $1`,
		store:     `UPDATE drivers SET private_enc = $1 WHERE id = $2`,
		clear:     `UPDATE drivers SET private_enc = NULL WHERE id = $1 AND private_enc IS NOT NULL`,
		readBatch: `SELECT id, ` + rosterPrivateColumns + `, private_enc FROM drivers WHERE id > $1 ORDER BY id LIMIT $2 FOR UPDATE`,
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

// syncRosterPrivate re-seals a row from the plaintext it was just written with. Without a key it clears the
// sealed copy instead, so a replica that cannot seal never leaves a stale one behind; a row it has just
// inserted has none to clear.
func syncRosterPrivate(ctx context.Context, tx *sql.Tx, cipher *credentials.Cipher, table rosterPrivateTable, id int64, inserted bool) error {
	if cipher == nil {
		if inserted {
			return nil
		}
		if _, err := tx.ExecContext(ctx, table.clear, id); err != nil {
			return fmt.Errorf("failed to clear sealed %s data: %w", table.name, err)
		}
		return nil
	}
	var private rosterPrivate
	if err := tx.QueryRowContext(ctx, table.read, id).
		Scan(&private.Address, &private.AddressName, &private.MatchedAddress, &private.Lat, &private.Lng); err != nil {
		return fmt.Errorf("failed to read %s data to seal: %w", table.name, err)
	}
	envelope, err := sealRosterPrivate(cipher, table.purpose, private)
	if err != nil {
		return fmt.Errorf("%s %d: %w", table.name, id, err)
	}
	if _, err := tx.ExecContext(ctx, table.store, envelope, id); err != nil {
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
