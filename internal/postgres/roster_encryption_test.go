package postgres_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/credentials"
	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/models"
	"github.com/aryan-binazir/ride-home-router/internal/postgres"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"

	"github.com/jackc/pgx/v5"
)

var rosterDataKey = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("d", 32)))

// sealedRosterRow opens the stored envelope with the data key, so a test fails if the blob is stale or readable without it.
func sealedRosterRow(t *testing.T, conn *pgx.Conn, table, purpose string, id int64) string {
	t.Helper()
	var envelope *string
	if err := conn.QueryRow(t.Context(), `SELECT private_enc FROM `+table+` WHERE id = $1`, id).Scan(&envelope); err != nil {
		t.Fatal(err)
	}
	if envelope == nil {
		return ""
	}
	cipher, err := credentials.New(rosterDataKey, "")
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := cipher.Open(*envelope, purpose)
	if err != nil {
		t.Fatalf("open %s %d: %v", table, id, err)
	}
	return plaintext
}

func openRosterEncryptionStore(t *testing.T) (*postgres.Store, *pgx.Conn, string) {
	t.Helper()
	url := postgrestest.DatabaseURL(t)
	store := postgrestest.OpenURL(t, url)
	if err := store.ConfigureDataEncryption(rosterDataKey, ""); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return store, conn, url
}

func TestRosterWritesSealHomeLocationWithTheDataKey(t *testing.T) {
	store, conn, url := openRosterEncryptionStore(t)
	ctx := t.Context()

	rider, err := store.Participants().CreateWithLabels(ctx, &models.Participant{Name: "Rider", Address: "1 Home Road", AddressName: "Home", MatchedAddress: "1 Home Rd, Town", Lat: 35.1, Lng: -78.1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID), `{"address":"1 Home Road","address_name":"Home","matched_address":"1 Home Rd, Town","lat":35.1,"lng":-78.1}`; got != want {
		t.Fatalf("sealed rider after create = %s, want %s", got, want)
	}
	var envelope string
	if err := conn.QueryRow(ctx, `SELECT private_enc FROM participants WHERE id = $1`, rider.ID).Scan(&envelope); err != nil {
		t.Fatal(err)
	}
	credentialCipher, _ := credentials.New(postgrestest.EncryptionKey, "")
	if _, err := credentialCipher.Open(envelope, "participant_private"); err == nil {
		t.Fatal("the credential key opened roster data")
	}

	rider.Address, rider.AddressName, rider.MatchedAddress = "2 New Road", "", ""
	if _, err := store.Participants().Update(ctx, rider); err != nil {
		t.Fatal(err)
	}
	if got, want := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID), `{"address":"2 New Road","address_name":"","matched_address":"","lat":35.1,"lng":-78.1}`; got != want {
		t.Fatalf("sealed rider after update = %s, want %s", got, want)
	}

	if err := store.Participants().UpdateCoordinates(ctx, rider.ID, "2 New Road", models.Coordinates{Lat: 36.5, Lng: -79.5}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.Participants().UpdateCoordinates(ctx, rider.ID, "1 Home Road", models.Coordinates{Lat: 1, Lng: 1}, time.Now()); err == nil {
		t.Fatal("coordinates attached to an address that had changed")
	}
	if got, want := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID), `{"address":"2 New Road","address_name":"","matched_address":"","lat":36.5,"lng":-79.5}`; got != want {
		t.Fatalf("sealed rider after coordinate refresh = %s, want %s", got, want)
	}

	if _, err := store.Participants().UpsertBatch(ctx, []*models.Participant{{Name: "Rider", Address: "2 New Road", AddressName: "Grandma", MatchedAddress: "2 New Rd, Town", Lat: 9, Lng: 9}}); err != nil {
		t.Fatal(err)
	}
	if got, want := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID), `{"address":"2 New Road","address_name":"Grandma","matched_address":"2 New Rd, Town","lat":36.5,"lng":-79.5}`; got != want {
		t.Fatalf("sealed rider after import update = %s, want %s", got, want)
	}

	driver, err := store.Drivers().CreateWithLabels(ctx, &models.Driver{Name: "Driver", Address: "5 Driver Lane", Lat: 35.5, Lng: -78.5, VehicleCapacity: 4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Drivers().UpdateCoordinates(ctx, driver.ID, "5 Driver Lane", models.Coordinates{Lat: 35.6, Lng: -78.6}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, want := sealedRosterRow(t, conn, "drivers", "driver_private", driver.ID), `{"address":"5 Driver Lane","address_name":"","matched_address":"","lat":35.6,"lng":-78.6}`; got != want {
		t.Fatalf("sealed driver = %s, want %s", got, want)
	}

	read, err := store.Participants().GetByID(ctx, rider.ID)
	if err != nil || read.Address != "2 New Road" || read.AddressName != "Grandma" || read.Lat != 36.5 {
		t.Fatalf("read after encrypted writes = %#v, %v", read, err)
	}

	keyless := postgrestest.OpenURL(t, url)
	read.AddressName = "Edited without the key"
	if _, err := keyless.Participants().Update(ctx, read); err != nil {
		t.Fatal(err)
	}
	if got := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID); got != "" {
		t.Fatalf("a replica without the data key left a stale sealed copy: %s", got)
	}
}

func TestEncryptRosterSealsMissingAndStaleRows(t *testing.T) {
	url := postgrestest.DatabaseURL(t)
	keyless := postgrestest.OpenURL(t, url)
	ctx := t.Context()
	before, err := keyless.Participants().CreateWithLabels(ctx, &models.Participant{Name: "Before Key", Address: "1 Old Road", Lat: 1, Lng: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := keyless.Drivers().CreateWithLabels(ctx, &models.Driver{Name: "Archived", Address: "3 Gone Road", Lat: 3, Lng: 4, VehicleCapacity: 4}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := keyless.Drivers().Delete(ctx, archived.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := keyless.EncryptRoster(ctx); err == nil {
		t.Fatal("backfill ran without a data key")
	}

	store := postgrestest.OpenURL(t, url)
	if err := store.ConfigureDataEncryption(rosterDataKey, ""); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	current, err := store.Participants().CreateWithLabels(ctx, &models.Participant{Name: "Current", Address: "7 Fresh Road", Lat: 5, Lng: 6}, nil)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := store.Participants().CreateWithLabels(ctx, &models.Participant{Name: "Stale", Address: "8 First Road", Lat: 7, Lng: 8}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A replica that predates the sealed column edits plaintext and leaves the blob behind.
	if _, err := conn.Exec(ctx, `UPDATE participants SET address = '9 Second Road' WHERE id = $1`, stale.ID); err != nil {
		t.Fatal(err)
	}

	result, err := store.EncryptRoster(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.Sealed != 3 || result.Current != 1 {
		t.Fatalf("EncryptRoster() = %+v, want 3 sealed (missing rider, archived driver, stale rider) and 1 current", result)
	}
	for id, want := range map[int64]string{
		before.ID:  `{"address":"1 Old Road","address_name":"","matched_address":"","lat":1,"lng":2}`,
		current.ID: `{"address":"7 Fresh Road","address_name":"","matched_address":"","lat":5,"lng":6}`,
		stale.ID:   `{"address":"9 Second Road","address_name":"","matched_address":"","lat":7,"lng":8}`,
	} {
		if got := sealedRosterRow(t, conn, "participants", "participant_private", id); got != want {
			t.Fatalf("participant %d sealed = %s, want %s", id, got, want)
		}
	}
	if got, want := sealedRosterRow(t, conn, "drivers", "driver_private", archived.ID), `{"address":"3 Gone Road","address_name":"","matched_address":"","lat":3,"lng":4}`; got != want {
		t.Fatalf("archived driver sealed = %s, want %s", got, want)
	}
	if again, err := store.EncryptRoster(ctx); err != nil || again.Sealed != 0 || again.Current != 4 {
		t.Fatalf("second EncryptRoster() = %+v, %v; want nothing left to seal", again, err)
	}
}

func TestEncryptRosterResealsRowsThatStillNeedTheRetiringKey(t *testing.T) {
	store, conn, url := openRosterEncryptionStore(t)
	ctx := t.Context()
	rider, err := store.Participants().CreateWithLabels(ctx, &models.Participant{Name: "Rider", Address: "1 Home Road", Lat: 1, Lng: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	newKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("n", 32)))
	rotating := postgrestest.OpenURL(t, url)
	if err := rotating.ConfigureDataEncryption(newKey, rosterDataKey); err != nil {
		t.Fatal(err)
	}
	if result, err := rotating.EncryptRoster(ctx); err != nil || result.Sealed != 1 {
		t.Fatalf("EncryptRoster() during rotation = %+v, %v; want the old-key row re-sealed", result, err)
	}
	var envelope string
	if err := conn.QueryRow(ctx, `SELECT private_enc FROM participants WHERE id = $1`, rider.ID).Scan(&envelope); err != nil {
		t.Fatal(err)
	}
	newOnly, _ := credentials.New(newKey, "")
	if _, err := newOnly.Open(envelope, "participant_private"); err != nil {
		t.Fatalf("row still needs the retiring key after the backfill: %v", err)
	}
}

func TestEncryptRosterCrossesBatchesAndCoexistsWithImports(t *testing.T) {
	store, conn, _ := openRosterEncryptionStore(t)
	ctx := t.Context()
	if _, err := conn.Exec(ctx, `INSERT INTO participants(id, name, address, lat, lng) SELECT i, 'Rider ' || i, i || ' Batch Road', 1, 2 FROM generate_series(-1, 450) AS i`); err != nil {
		t.Fatal(err)
	}
	// An import updating rows in descending ID order used to deadlock with the backfill's ascending row locks.
	batch := make([]*models.Participant, 0, 450)
	for i := 450; i >= 1; i-- {
		batch = append(batch, &models.Participant{Name: fmt.Sprintf("Rider %d", i), Address: fmt.Sprintf("%d Batch Road", i), AddressName: "Imported"})
	}
	importDone := make(chan error, 1)
	go func() {
		_, err := store.Participants().UpsertBatch(ctx, batch)
		importDone <- err
	}()
	result, err := store.EncryptRoster(ctx)
	if err != nil {
		t.Fatalf("EncryptRoster() alongside an import: %v", err)
	}
	if err := <-importDone; err != nil {
		t.Fatalf("import alongside the backfill: %v", err)
	}
	if result.Sealed+result.Current != 452 {
		t.Fatalf("EncryptRoster() = %+v, want all 452 rows visited across batches, including IDs 0 and -1", result)
	}
	var unsealed int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM participants WHERE private_enc IS NULL`).Scan(&unsealed); err != nil || unsealed != 0 {
		t.Fatalf("rows left unsealed = %d, %v", unsealed, err)
	}
}

func TestRosterWriteRollsBackWhenSealingFails(t *testing.T) {
	store, conn, _ := openRosterEncryptionStore(t)
	ctx := t.Context()
	rider, err := store.Participants().CreateWithLabels(ctx, &models.Participant{Name: "Rider", Address: "1 Home Road", Lat: 1, Lng: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// JSON cannot carry NaN, so sealing fails after the plaintext update inside the same transaction.
	if err := store.Participants().UpdateCoordinates(ctx, rider.ID, "1 Home Road", models.Coordinates{Lat: math.NaN(), Lng: 3}, time.Now()); err == nil {
		t.Fatal("unsealable coordinates were stored")
	}
	if got, want := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID), `{"address":"1 Home Road","address_name":"","matched_address":"","lat":1,"lng":2}`; got != want {
		t.Fatalf("sealed rider after failed write = %s, want %s", got, want)
	}
	read, err := store.Participants().GetByID(ctx, rider.ID)
	if err != nil || read.Lat != 1 || read.Lng != 2 {
		t.Fatalf("plaintext after failed write = %#v, %v; want the write rolled back", read, err)
	}
}

func TestDataEncryptionConfiguration(t *testing.T) {
	store := postgrestest.Open(t)
	if err := store.ConfigureDataEncryption("", ""); err != nil {
		t.Fatalf("an unset data key must keep today's behaviour: %v", err)
	}
	if err := store.ConfigureDataEncryption("not-a-key", ""); err == nil {
		t.Fatal("malformed data key accepted")
	}
	if err := store.ConfigureDataEncryption("", rosterDataKey); err == nil {
		t.Fatal("previous data key accepted without a primary key")
	}
}

func TestImportCommitSealsRosterRowsInsideTheWorkflowTransaction(t *testing.T) {
	store, conn, _ := openRosterEncryptionStore(t)
	ctx := t.Context()
	if err := store.Workflows().Create(ctx, "import", "import-1", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	rider := &models.Participant{Name: "Imported Rider", Address: "4 Import Road", Lat: 4, Lng: 5}
	driver := &models.Driver{Name: "Imported Driver", Address: "6 Import Road", Lat: 6, Lng: 7, VehicleCapacity: 4}
	err := store.Workflows().Transact(ctx, "import", "import-1", time.Hour, func(_ *database.WorkflowRecord, writes database.WorkflowWrites) error {
		if _, err := writes.UpsertParticipants(ctx, []*models.Participant{rider}); err != nil {
			return err
		}
		_, err := writes.UpsertDrivers(ctx, []*models.Driver{driver})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sealedRosterRow(t, conn, "participants", "participant_private", rider.ID), `{"address":"4 Import Road","address_name":"","matched_address":"","lat":4,"lng":5}`; got != want {
		t.Fatalf("sealed imported rider = %s, want %s", got, want)
	}
	if got, want := sealedRosterRow(t, conn, "drivers", "driver_private", driver.ID), `{"address":"6 Import Road","address_name":"","matched_address":"","lat":6,"lng":7}`; got != want {
		t.Fatalf("sealed imported driver = %s, want %s", got, want)
	}
}
