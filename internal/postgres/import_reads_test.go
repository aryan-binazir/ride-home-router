package postgres_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/postgres/postgrestest"
)

func TestImportSummaryCountsJobsAndSelectedValidRows(t *testing.T) {
	db := postgrestest.Open(t)
	ctx := t.Context()
	if err := db.Workflows().Create(ctx, "import", "summary", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	err := db.Workflows().Transact(ctx, "import", "summary", time.Hour, func(_ *database.WorkflowRecord, w database.WorkflowWrites) error {
		return w.StageImport(ctx, "summary", []database.ImportRow{
			{Index: 0, Data: []byte(`{}`), Selected: true},
			{Index: 1, Data: []byte(`{"Errors":null}`), Selected: true},
			{Index: 2, Data: []byte(`{"Errors":[]}`), Selected: false},
			{Index: 3, Data: []byte(`{"Errors":["invalid"]}`), Selected: true},
			{Index: 4, Data: []byte(`{"Errors":[]}`), Selected: true},
		}, []database.ImportJob{{Index: 0, Address: "Shared", Rows: []int{0, 1}}, {Index: 1, Address: "Other", Rows: []int{2, 4}}})
	})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := db.ImportJobs().Summary(ctx, "summary")
	if err != nil || summary.Done != 0 || summary.Total != 2 || summary.RowCount != 5 || summary.SelectedCount != 3 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	job, ok, err := db.ImportJobs().Claim(ctx, "summary-claim", time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim: %v %v", ok, err)
	}
	if err := db.ImportJobs().Finish(ctx, job, []database.ImportRow{{Index: 0, Data: []byte(`{"Errors":["failed"]}`)}, {Index: 1, Data: []byte(`{"Errors":["failed"]}`)}}, true); err != nil {
		t.Fatal(err)
	}
	summary, err = db.ImportJobs().Summary(ctx, "summary")
	if err != nil || summary.Done != 1 || summary.Total != 2 || summary.RowCount != 5 || summary.SelectedCount != 1 {
		t.Fatalf("finished summary=%+v err=%v", summary, err)
	}
	summary, err = db.ImportJobs().Summary(ctx, "missing")
	if err != nil || summary.RowCount != 0 || summary.Total != 0 {
		t.Fatalf("empty summary=%+v err=%v", summary, err)
	}
}

func TestImportSummaryKeepsPendingRowsRunningWithoutJobs(t *testing.T) {
	db := postgrestest.Open(t)
	ctx := t.Context()
	if err := db.Workflows().Create(ctx, "import", "pending", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	err := db.Workflows().Transact(ctx, "import", "pending", time.Hour, func(_ *database.WorkflowRecord, w database.WorkflowWrites) error {
		return w.StageImport(ctx, "pending", []database.ImportRow{{Index: 0, Data: []byte(`{"Errors":null,"NeedsGeocoding":true}`), Selected: true}}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := db.ImportJobs().Summary(ctx, "pending")
	if err != nil || !summary.Running || summary.Done != 0 || summary.Total != 0 || summary.SelectedCount != 1 {
		t.Fatalf("pending summary=%+v err=%v", summary, err)
	}
}

func TestImportRowsByIndicesReturnsOnlyRequestedRows(t *testing.T) {
	db := postgrestest.Open(t)
	ctx := t.Context()
	if err := db.Workflows().Create(ctx, "import", "subset", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	err := db.Workflows().Transact(ctx, "import", "subset", time.Hour, func(_ *database.WorkflowRecord, w database.WorkflowWrites) error {
		return w.StageImport(ctx, "subset", []database.ImportRow{
			{Index: 0, Data: []byte(`{"Name":"First"}`)},
			{Index: 1, Data: []byte(`{"Name":"Unrelated"}`)},
			{Index: 2, Data: []byte(`{"Name":"Third"}`)},
		}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.ImportJobs().RowsByIndices(ctx, "subset", []int{2, 0})
	if err != nil || len(rows) != 2 {
		t.Fatalf("subset=%+v err=%v", rows, err)
	}
	if rows[0].Index != 0 || rows[1].Index != 2 {
		t.Fatalf("unexpected rows: %+v", rows)
	}
	if _, err := db.ImportJobs().RowsByIndices(ctx, "subset", []int{0, 8}); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("missing row: %v", err)
	}
	rows, err = db.ImportJobs().RowsByIndices(ctx, "subset", nil)
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty selection=%+v err=%v", rows, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := db.ImportJobs().RowsByIndices(canceled, "subset", []int{0}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestStageImportPreservesJobAddressesAndRowIndices(t *testing.T) {
	db := postgrestest.Open(t)
	ctx := t.Context()
	if err := db.Workflows().Create(ctx, "import", "staged-jobs", []byte(`{}`), time.Hour); err != nil {
		t.Fatal(err)
	}
	rows := make([]database.ImportRow, 6)
	for i := range rows {
		rows[i] = database.ImportRow{Index: i, Data: []byte(`{}`)}
	}
	want := []database.ImportJob{
		{Index: 0, Address: "O'Brien \"Flat 2\", 12\\3 Rue de l'Église, {1,2} [3] <b>&</b> \\u0041 東京都 🚲\ttab\nline end", Rows: []int{5, 0, 2}},
		{Index: 1, Address: "Single", Rows: []int{1}},
		{Index: 2, Address: "", Rows: []int{}},
		{Index: 7, Address: "NULL", Rows: []int{4, 3}},
	}
	err := db.Workflows().Transact(ctx, "import", "staged-jobs", time.Hour, func(_ *database.WorkflowRecord, w database.WorkflowWrites) error {
		return w.StageImport(ctx, "staged-jobs", rows, want)
	})
	if err != nil {
		t.Fatal(err)
	}
	if done, total, err := db.ImportJobs().Progress(ctx, "staged-jobs"); err != nil || done != 0 || total != len(want) {
		t.Fatalf("progress=%d/%d err=%v", done, total, err)
	}
	for _, job := range want {
		got, ok, err := db.ImportJobs().Claim(ctx, "claim", time.Minute)
		if err != nil || !ok {
			t.Fatalf("claim job %d: %v %v", job.Index, ok, err)
		}
		if got.SessionID != "staged-jobs" || got.Index != job.Index || got.Address != job.Address || !slices.Equal(got.Rows, job.Rows) || got.Rows == nil {
			t.Fatalf("staged job = %#v, want %#v", got, job)
		}
	}
	if _, ok, err := db.ImportJobs().Claim(ctx, "claim", time.Minute); err != nil || ok {
		t.Fatalf("extra job claimed: %v %v", ok, err)
	}
}
