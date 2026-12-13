package postgres_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

type rosterHome struct {
	Address        string  `json:"address"`
	AddressName    string  `json:"address_name"`
	MatchedAddress string  `json:"matched_address"`
	Lat            float64 `json:"lat"`
	Lng            float64 `json:"lng"`
}

// rosterKindWrites runs each store write for one roster table, so both tables' statements face the same checks.
type rosterKindWrites struct {
	table, purpose string
	create         func(*postgres.Store, string, rosterHome) (int64, error)
	update         func(*postgres.Store, int64, string, rosterHome) error
	// importRows returns the ID each row was written to.
	importRows  func(*postgres.Store, []string, []rosterHome) ([]int64, error)
	coordinates func(*postgres.Store, int64, string, models.Coordinates) error
}

func rosterKinds(ctx context.Context) []rosterKindWrites {
	return []rosterKindWrites{
		{
			table: "participants", purpose: "participant_private",
			create: func(store *postgres.Store, name string, h rosterHome) (int64, error) {
				p, err := store.Participants().Create(ctx, &models.Participant{Name: name, Address: h.Address, AddressName: h.AddressName, MatchedAddress: h.MatchedAddress, Lat: h.Lat, Lng: h.Lng})
				if err != nil {
					return 0, err
				}
				return p.ID, nil
			},
			update: func(store *postgres.Store, id int64, name string, h rosterHome) error {
				_, err := store.Participants().Update(ctx, &models.Participant{ID: id, Name: name, Address: h.Address, AddressName: h.AddressName, MatchedAddress: h.MatchedAddress, Lat: h.Lat, Lng: h.Lng})
				return err
			},
			importRows: func(store *postgres.Store, names []string, homes []rosterHome) ([]int64, error) {
				rows := make([]*models.Participant, len(homes))
				for i, h := range homes {
					rows[i] = &models.Participant{Name: names[i], Address: h.Address, AddressName: h.AddressName, MatchedAddress: h.MatchedAddress, Lat: h.Lat, Lng: h.Lng}
				}
				_, err := store.Participants().UpsertBatch(ctx, rows)
				ids := make([]int64, len(rows))
				for i, row := range rows {
					ids[i] = row.ID
				}
				return ids, err
			},
			coordinates: func(store *postgres.Store, id int64, address string, coords models.Coordinates) error {
				return store.Participants().UpdateCoordinates(ctx, id, address, coords, time.Now())
			},
		},
		{
			table: "drivers", purpose: "driver_private",
			create: func(store *postgres.Store, name string, h rosterHome) (int64, error) {
				d, err := store.Drivers().Create(ctx, &models.Driver{Name: name, Address: h.Address, AddressName: h.AddressName, MatchedAddress: h.MatchedAddress, Lat: h.Lat, Lng: h.Lng, VehicleCapacity: 4})
				if err != nil {
					return 0, err
				}
				return d.ID, nil
			},
			update: func(store *postgres.Store, id int64, name string, h rosterHome) error {
				_, err := store.Drivers().Update(ctx, &models.Driver{ID: id, Name: name, Address: h.Address, AddressName: h.AddressName, MatchedAddress: h.MatchedAddress, Lat: h.Lat, Lng: h.Lng, VehicleCapacity: 4})
				return err
			},
			importRows: func(store *postgres.Store, names []string, homes []rosterHome) ([]int64, error) {
				rows := make([]*models.Driver, len(homes))
				for i, h := range homes {
					rows[i] = &models.Driver{Name: names[i], Address: h.Address, AddressName: h.AddressName, MatchedAddress: h.MatchedAddress, Lat: h.Lat, Lng: h.Lng}
				}
				_, err := store.Drivers().UpsertBatch(ctx, rows)
				ids := make([]int64, len(rows))
				for i, row := range rows {
					ids[i] = row.ID
				}
				return ids, err
			},
			coordinates: func(store *postgres.Store, id int64, address string, coords models.Coordinates) error {
				return store.Drivers().UpdateCoordinates(ctx, id, address, coords, time.Now())
			},
		},
	}
}

// A write path that seals the values it was given, where the statement kept the row's own, would pass a check
// against the arguments. These compare the sealed copy with the plaintext columns the database actually holds.
func TestEveryRosterWritePathSealsTheHomeLocationTheRowHolds(t *testing.T) {
	for _, kind := range rosterKinds(t.Context()) {
		t.Run(kind.table, func(t *testing.T) {
			store, conn, url := openRosterEncryptionStore(t)
			keyless := postgrestest.OpenURL(t, url)
			ctx := t.Context()
			dataCipher, err := credentials.New(rosterDataKey, "")
			if err != nil {
				t.Fatal(err)
			}

			// requireSealed names the write path and the differing side, never the home location itself.
			requireSealed := func(path string, id int64, want rosterHome) {
				t.Helper()
				var stored, sealed rosterHome
				var envelope *string
				if err := conn.QueryRow(ctx, `SELECT address, COALESCE(address_name, ''), matched_address, lat, lng, private_enc FROM `+kind.table+` WHERE id = $1`, id).
					Scan(&stored.Address, &stored.AddressName, &stored.MatchedAddress, &stored.Lat, &stored.Lng, &envelope); err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				if stored != want {
					t.Fatalf("%s: plaintext columns are not what the write should have left", path)
				}
				if envelope == nil {
					t.Fatalf("%s: row left unsealed", path)
				}
				plaintext, err := dataCipher.Open(*envelope, kind.purpose)
				if err != nil {
					t.Fatalf("%s: the data key does not open the sealed copy: %v", path, err)
				}
				decoder := json.NewDecoder(strings.NewReader(plaintext))
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&sealed); err != nil {
					t.Fatalf("%s: sealed copy is not a home location: %v", path, err)
				}
				if sealed != stored {
					t.Fatalf("%s: sealed copy differs from the row's plaintext columns", path)
				}
			}
			requireUnsealed := func(path string, id int64) {
				t.Helper()
				var sealed bool
				if err := conn.QueryRow(ctx, `SELECT private_enc IS NOT NULL FROM `+kind.table+` WHERE id = $1`, id).Scan(&sealed); err != nil || sealed {
					t.Fatalf("%s: a store without the data key left a sealed copy behind (sealed %t, %v)", path, sealed, err)
				}
			}
			must := func(path string, err error) {
				t.Helper()
				if err != nil {
					t.Fatalf("%s: %v", path, err)
				}
			}

			home := rosterHome{Address: "1 Home Road", AddressName: "Home", MatchedAddress: "1 Home Rd, Town", Lat: 35.1, Lng: -78.1}
			id, err := kind.create(store, "Pat", home)
			must("create", err)
			requireSealed("create", id, home)

			home = rosterHome{Address: "2 New Road", Lat: 36.25, Lng: -79.5}
			must("update", kind.update(store, id, "Pat", home))
			requireSealed("update", id, home)

			// An import owns the label and the matched address; the address and coordinates stay the row's own.
			ids, err := kind.importRows(store, []string{"Pat", "Imported"}, []rosterHome{
				{Address: "2 New Road", AddressName: "Grandma", MatchedAddress: "2 New Rd, Town", Lat: 9, Lng: 9},
				{Address: "3 Import Road", MatchedAddress: "3 Import Rd, Town", Lat: 3, Lng: 4},
			})
			must("import", err)
			if ids[0] != id {
				t.Fatal("import update: the import did not update the existing row")
			}
			home.AddressName, home.MatchedAddress = "Grandma", "2 New Rd, Town"
			requireSealed("import update", id, home)
			requireSealed("import insert", ids[1], rosterHome{Address: "3 Import Road", MatchedAddress: "3 Import Rd, Town", Lat: 3, Lng: 4})

			_, err = kind.importRows(store, []string{"Pat"}, []rosterHome{{Address: "2 New Road", Lat: 9, Lng: 9}})
			must("import update without a label", err)
			home.MatchedAddress = ""
			requireSealed("import update without a label", id, home)

			// One file can name the same person twice, updating a row twice or updating a row it has just inserted.
			ids, err = kind.importRows(store, []string{"Pat", "Twice", "Pat", "Twice"}, []rosterHome{
				{Address: "2 New Road", AddressName: "First"},
				{Address: "4 Twice Road", Lat: 1, Lng: 2},
				{Address: "2 New Road", AddressName: "Second", MatchedAddress: "2 New Rd"},
				{Address: "4 Twice Road", AddressName: "Later"},
			})
			must("import with repeated rows", err)
			if ids[1] != ids[3] {
				t.Fatal("import with repeated rows: the repeated new row was inserted twice")
			}
			home.AddressName, home.MatchedAddress = "Second", "2 New Rd"
			requireSealed("import updating a row twice", id, home)
			requireSealed("import updating a row it inserted", ids[1], rosterHome{Address: "4 Twice Road", AddressName: "Later", Lat: 1, Lng: 2})

			home.Lat, home.Lng = 40.5, -80.5
			must("coordinate refresh", kind.coordinates(store, id, home.Address, models.Coordinates{Lat: home.Lat, Lng: home.Lng}))
			requireSealed("coordinate refresh", id, home)

			must("keyless coordinate refresh", kind.coordinates(keyless, id, home.Address, models.Coordinates{Lat: 41, Lng: -81}))
			requireUnsealed("keyless coordinate refresh", id)

			home = rosterHome{Address: "5 Last Road", AddressName: "Last", Lat: 42, Lng: -82}
			must("update of an unsealed row", kind.update(store, id, "Pat", home))
			requireSealed("update of an unsealed row", id, home)
			_, err = kind.importRows(keyless, []string{"Pat", "Keyless Import"}, []rosterHome{{Address: "5 Last Road"}, {Address: "6 Keyless Road", Lat: 5, Lng: 6}})
			must("keyless import", err)
			requireUnsealed("keyless import update", id)

			_, err = kind.importRows(store, []string{"Pat"}, []rosterHome{{Address: "5 Last Road"}})
			must("import update of an unsealed row", err)
			requireSealed("import update of an unsealed row", id, home)
			must("keyless update", kind.update(keyless, id, "Pat", home))
			requireUnsealed("keyless update", id)

			keylessID, err := kind.create(keyless, "Keyless", rosterHome{Address: "7 Keyless Road", Lat: 7, Lng: 8})
			must("keyless create", err)
			requireUnsealed("keyless create", keylessID)
			var unsealed int
			if err := conn.QueryRow(ctx, `SELECT count(*) FROM `+kind.table+` WHERE private_enc IS NULL`).Scan(&unsealed); err != nil || unsealed != 3 {
				t.Fatalf("unsealed rows = %d, %v; want the three a keyless store wrote last", unsealed, err)
			}
		})
	}
}
