package importer

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
	"github.com/jackc/pgx/v5"
)

// Enumerate complete two-row reviews, including two spellings of one driver.
// Observe the committed roster, independently of the import's own counters.
func TestDriverImportCapacityBound(t *testing.T) {
	ctx := t.Context()
	url := postgrestest.DatabaseURL(t)
	db := postgrestest.OpenURL(t, url)
	store := durableTestStore(t, db, successfulTestGeocoder())
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()

	encode := func(v any) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	header := encode(importHeader{Kind: KindDriver, Status: StatusPreviewing})
	type identity struct{ name, address string }
	first := identity{"alex", "1 main"}
	cases := 0
	for _, second := range []identity{first, {"alex", "2 main"}, {"sam", "1 main"}} {
		keys := [2]identity{first, second}
		seeds := keys
		if second == first {
			seeds[1] = identity{"alex", "2 main"} // unrelated driver must survive
		}
		for code := range 4 * 4 * 4 * 9 * 2 {
			// Each bit pair describes rows 0 and 1. Each base-three digit
			// describes an omitted, cleared or checked final checkbox.
			seed, valid, stored := code%4, code/4%4, code/16%4
			delta, mapped := code/64%9, code/576 == 1
			patch := map[int]bool{}
			want := map[identity]int{}
			var counts CommitResult
			var batch pgx.Batch
			batch.Queue("DELETE FROM drivers")
			batch.Queue("DELETE FROM workflow_sessions WHERE kind='import'")
			batch.Queue("INSERT INTO workflow_sessions(kind,id,payload,expires_at) VALUES ('import','review',$1,now()+interval '1 hour')", header)
			for i, key := range seeds {
				if seed&(1<<i) != 0 {
					want[key] = 2 + i
					batch.Queue("INSERT INTO drivers(name,address,lat,lng,vehicle_capacity) VALUES ($1,$2,40,-73,$3)", key.name, key.address, want[key])
				}
			}
			final := stored
			for i, key := range keys {
				selected := stored&(1<<i) != 0
				eligible := valid&(1<<i) != 0
				row := Row{SourceRow: i + 2, Name: key.name, Address: key.address, CapacityUnmapped: !mapped, Capacity: 4, HasCoordinates: eligible}
				if i == 1 && second == first {
					row.Name, row.Address, row.DuplicateInFile = "ALEX", "1  MAIN", true
				}
				if mapped {
					row.Capacity = [2]int{1, 50}[i]
				}
				if eligible {
					row.Lat, row.Lng = 40, -73
				} else {
					row.Errors = []string{"invalid input"}
				}
				batch.Queue("INSERT INTO import_rows(session_id,row_index,payload,selected) VALUES ('review',$1,$2,$3)", i, encode(row), selected)

				switch delta % 3 {
				case 1:
					patch[i] = false
					final &^= 1 << i
				case 2:
					patch[i] = true
					final |= 1 << i
				}
				delta /= 3
			}

			// The last approved source position determines mapped capacity.
			for i, key := range keys {
				if valid&final&(1<<i) == 0 {
					counts.NotSelected++
					continue
				}
				if _, exists := want[key]; exists {
					counts.Updated++
				} else {
					counts.Created++
					want[key] = 4
				}
				if mapped {
					want[key] = 1
					if i == 1 {
						want[key] = 50
					}
				}
			}
			if err := conn.SendBatch(ctx, &batch).Close(); err != nil {
				t.Fatal(err)
			}
			result, err := store.CommitRowsPatch(ctx, "review", patch)
			if err != nil {
				t.Fatalf("second=%v code=%d commit: %v", second, code, err)
			}
			drivers, err := db.Drivers().List(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			got := map[identity]int{}
			for _, d := range drivers {
				key := identity{strings.ToLower(d.Name), strings.ToLower(strings.Join(strings.Fields(d.Address), " "))}
				got[key] = d.VehicleCapacity
			}
			if len(drivers) != len(want) || !maps.Equal(got, want) || result.Result != counts {
				t.Fatalf("driver capacity mismatch: second=%v seed=%02b valid=%02b stored=%02b patch=%v mapped=%t got %d drivers %v %+v want %v %+v", second, seed, valid, stored, patch, mapped, len(drivers), got, result.Result, want, counts)
			}
			cases++
		}
	}
	if cases != 3456 {
		t.Fatalf("checked %d cases, want 3456", cases)
	}
	t.Logf("checked %d driver reviews", cases)
}
