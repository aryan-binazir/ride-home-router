package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/geocoding"
)

type storedGridRow struct {
	SourceRow               int
	Cells, Errors, Warnings []string
	XLSX                    bool
}
type storedGrid struct {
	Headers, Warnings []string
	Rows              []storedGridRow
}

func storeGrid(g Grid) *storedGrid {
	p := &storedGrid{Headers: g.Headers, Warnings: g.Warnings, Rows: make([]storedGridRow, len(g.rows))}
	for i, r := range g.rows {
		p.Rows[i] = storedGridRow{r.sourceRow, r.cells, r.errors, r.warnings, r.xlsx}
	}
	return p
}

func (p *storedGrid) grid() Grid {
	if p == nil {
		return Grid{}
	}
	g := Grid{Headers: p.Headers, Warnings: p.Warnings, rows: make([]gridRow, len(p.Rows))}
	for i, r := range p.Rows {
		g.rows[i] = gridRow{sourceRow: r.SourceRow, cells: r.Cells, errors: r.Errors, warnings: r.Warnings, xlsx: r.XLSX}
	}
	return g
}

type importHeader struct {
	Kind     Kind
	Filename string
	Grid     *storedGrid `json:",omitempty"`
	Mapping  Mapping
	Status   Status
	Failure  string
	Result   CommitResult
}

func NewPersistentStore(parent context.Context, g geocoding.Geocoder, db database.DataStore, records database.WorkflowRepository, jobs database.ImportJobRepository) *Store {
	if records == nil || jobs == nil {
		panic("importer: shared workflow storage is required")
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	s := &Store{geocoder: g, db: db, records: records, durableJobs: jobs, ttl: defaultSessionTTL, workerCancel: cancel, workerDone: make(chan struct{}), workerWake: make(chan struct{}, 1)}
	go s.durableWorker(ctx)
	return s
}

func (s *Store) CreateContext(ctx context.Context, kind Kind, filename string, grid *Grid) (Snapshot, error) {
	select {
	case <-s.workerDone:
		return Snapshot{}, ErrStoreClosed
	default:
	}
	if grid == nil {
		return Snapshot{}, errors.New("import grid is required")
	}
	if kind != KindParticipant && kind != KindDriver {
		return Snapshot{}, errors.New("unsupported roster kind")
	}
	id := newSessionID()
	header := importHeader{Kind: kind, Filename: filename, Grid: storeGrid(*grid), Mapping: AutoMap(grid.Headers), Status: StatusMapping}
	data, err := json.Marshal(header)
	if err != nil {
		return Snapshot{}, err
	}
	if err = s.records.Create(ctx, "import", id, data, s.ttl); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{ID: id, Kind: kind, Filename: filename, Grid: copyGrid(*grid), Mapping: header.Mapping, Status: StatusMapping}, nil
}

func (s *Store) Load(ctx context.Context, id string) (Snapshot, bool, error) {
	record, err := s.records.Load(ctx, "import", id, s.ttl)
	if errors.Is(err, database.ErrNotFound) {
		return Snapshot{}, false, nil
	}
	if err != nil {
		return Snapshot{}, false, err
	}
	var header importHeader
	if err = json.Unmarshal(record.Data, &header); err != nil {
		return Snapshot{}, false, err
	}
	snapshot := Snapshot{ID: id, Kind: header.Kind, Filename: header.Filename, Grid: header.Grid.grid(), Mapping: header.Mapping, Status: header.Status, Failure: header.Failure, CommitResult: header.Result}
	done, total, err := s.durableJobs.Progress(ctx, id)
	if err != nil {
		return Snapshot{}, false, err
	}
	stored, err := s.durableJobs.Rows(ctx, id)
	if err != nil {
		return Snapshot{}, false, err
	}
	snapshot.Rows, snapshot.Selected, err = decodeImportRows(stored)
	if err != nil {
		return Snapshot{}, false, err
	}
	snapshot.GeocodeProgress = geocodeProgress(done, total, snapshot.Rows)
	return snapshot, true, nil
}

func geocodeProgress(done, total int, rows []Row) GeocodeProgress {
	running := done < total
	for i := range rows {
		if rows[i].NeedsGeocoding {
			running = true
			break
		}
	}
	return GeocodeProgress{Done: done, Total: total, Running: running}
}

// LoadProgress extends the same sliding expiry as Load, without fetching rows.
func (s *Store) LoadProgress(ctx context.Context, id string) (ProgressSnapshot, bool, error) {
	record, err := s.records.Load(ctx, "import", id, s.ttl)
	if errors.Is(err, database.ErrNotFound) {
		return ProgressSnapshot{}, false, nil
	}
	if err != nil {
		return ProgressSnapshot{}, false, err
	}
	var header importHeader
	if err := json.Unmarshal(record.Data, &header); err != nil {
		return ProgressSnapshot{}, false, err
	}
	counts, err := s.durableJobs.Summary(ctx, id)
	if err != nil {
		return ProgressSnapshot{}, false, err
	}
	return importProgressSnapshot(id, header.Status, counts), true, nil
}

func (s *Store) LoadReviewPage(ctx context.Context, id string, requested int) (ReviewPage, error) {
	var page ReviewPage
	err := s.records.Transact(ctx, "import", id, s.ttl, func(record *database.WorkflowRecord, w database.WorkflowWrites) error {
		var header importHeader
		if err := json.Unmarshal(record.Data, &header); err != nil {
			return err
		}
		if record.Consumed || header.Status != StatusPreviewing && header.Status != StatusCommitting {
			return ErrInvalidSessionState
		}
		counts, err := w.ImportSummary(ctx, id)
		if err != nil {
			return err
		}
		start := max(0, requested)
		if counts.RowCount == 0 {
			start = 0
		} else if start >= counts.RowCount {
			start = (counts.RowCount - 1) / ReviewPageSize * ReviewPageSize
		}
		end := min(counts.RowCount, start+ReviewPageSize)
		indices := make([]int, end-start)
		for i := range indices {
			indices[i] = start + i
		}
		stored, err := w.ImportRowsByIndices(ctx, id, indices)
		if err != nil {
			return err
		}
		page = ReviewPage{ProgressSnapshot: importProgressSnapshot(id, header.Status, counts), Kind: header.Kind, Filename: header.Filename, Warnings: header.Grid.grid().Warnings, Offset: start, Previous: max(0, start-ReviewPageSize), Rows: make([]ReviewRow, len(stored))}
		if end < counts.RowCount {
			page.Next = end
		}
		for i, row := range stored {
			if row.Index != start+i {
				return errors.New("invalid import row sequence")
			}
			if err := decodeImportRow(row, &page.Rows[i].Row); err != nil {
				return err
			}
			page.Rows[i].Index = row.Index
			page.Rows[i].Selected = row.Selected
		}
		return nil
	})
	if errors.Is(err, database.ErrNotFound) {
		err = ErrSessionNotFound
	}
	if err != nil {
		return ReviewPage{}, err
	}
	return page, nil
}

func importProgressSnapshot(id string, status Status, counts database.ImportProgress) ProgressSnapshot {
	return ProgressSnapshot{ID: id, Status: status, GeocodeProgress: GeocodeProgress{Done: counts.Done, Total: counts.Total, Running: counts.Running}, RowCount: counts.RowCount, SelectedCount: counts.SelectedCount}
}

func decodeImportRow(stored database.ImportRow, row *Row) error {
	if err := json.Unmarshal(stored.Data, row); err != nil {
		return fmt.Errorf("decode import row %d: %w", stored.Index, err)
	}
	return nil
}

func decodeImportRows(stored []database.ImportRow) ([]Row, []bool, error) {
	rows := make([]Row, len(stored))
	selected := make([]bool, len(stored))
	for i, r := range stored {
		if r.Index != i {
			return nil, nil, errors.New("invalid import row sequence")
		}
		if err := decodeImportRow(r, &rows[i]); err != nil {
			return nil, nil, err
		}
		selected[i] = r.Selected
	}
	return rows, selected, nil
}

func (s *Store) ApplyMapping(ctx context.Context, id string, mapping Mapping) (Snapshot, error) {
	record, err := s.records.Load(ctx, "import", id, s.ttl)
	if errors.Is(err, database.ErrNotFound) {
		return Snapshot{}, ErrSessionNotFound
	}
	if err != nil {
		return Snapshot{}, err
	}
	var header importHeader
	if err = json.Unmarshal(record.Data, &header); err != nil {
		return Snapshot{}, err
	}
	if header.Status != StatusMapping {
		return Snapshot{}, ErrInvalidSessionState
	}
	existing, err := s.listExisting(ctx, header.Kind)
	if err != nil {
		return Snapshot{}, err
	}
	grid := header.Grid.grid()
	rows := Validate(&grid, mapping, header.Kind, existing)
	groups := geocodeGroups(rows)
	if len(groups) > MaxGeocodeAddresses {
		return Snapshot{}, ErrTooManyGeocodeAddresses
	}
	stored := make([]database.ImportRow, len(rows))
	selections := defaultSelections(rows)
	for i := range rows {
		if len(rows[i].Errors) > 0 {
			rows[i].NeedsGeocoding = false
		}
		data, err := json.Marshal(rows[i])
		if err != nil {
			return Snapshot{}, err
		}
		stored[i] = database.ImportRow{Index: i, Data: data, Selected: selections[i]}
	}
	jobs := make([]database.ImportJob, len(groups))
	for i, g := range groups {
		jobs[i] = database.ImportJob{SessionID: id, Index: i, Address: g.address, Rows: g.rows}
	}
	err = s.records.Transact(ctx, "import", id, s.ttl, func(current *database.WorkflowRecord, w database.WorkflowWrites) error {
		if current.Revision != record.Revision || current.Consumed {
			return database.ErrWorkflowConflict
		}
		if err := w.StageImport(ctx, id, stored, jobs); err != nil {
			return err
		}
		header.Grid.Rows = nil
		header.Mapping = copyMapping(mapping)
		header.Status = StatusPreviewing
		data, err := json.Marshal(header)
		current.Data = data
		return err
	})
	if err != nil {
		return Snapshot{}, err
	}
	s.coalesceGeocoderWake()
	return Snapshot{ID: id, Kind: header.Kind, Filename: header.Filename, Grid: header.Grid.grid(), Mapping: header.Mapping, Rows: rows, Selected: selections, GeocodeProgress: geocodeProgress(0, len(jobs), rows), Status: header.Status, Failure: header.Failure, CommitResult: header.Result}, nil
}

func (s *Store) coalesceGeocoderWake() {
	select {
	case s.workerWake <- struct{}{}:
	default:
	}
}

func (s *Store) SelectRowsContext(ctx context.Context, id string, selected []bool) (Snapshot, error) {
	err := s.records.Transact(ctx, "import", id, s.ttl, func(record *database.WorkflowRecord, w database.WorkflowWrites) error {
		var h importHeader
		if err := json.Unmarshal(record.Data, &h); err != nil {
			return err
		}
		if h.Status != StatusPreviewing || record.Consumed {
			return ErrInvalidSessionState
		}
		err := w.SelectImportRows(ctx, id, selected)
		if errors.Is(err, database.ErrInvalidWorkflowSelection) {
			return ErrInvalidSelection
		}
		return err
	})
	if err != nil {
		return Snapshot{}, err
	}
	result, _, err := s.Load(ctx, id)
	return result, err
}

func (s *Store) commitPersistent(ctx context.Context, id string, selection []bool, patch map[int]bool) (CommittedImport, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultCommitTimeout)
	defer cancel()
	var committed CommittedImport
	err := s.records.Transact(ctx, "import", id, s.ttl, func(record *database.WorkflowRecord, w database.WorkflowWrites) error {
		if record.Consumed {
			return ErrCommitConsumed
		}
		var h importHeader
		if err := json.Unmarshal(record.Data, &h); err != nil {
			return err
		}
		if h.Status != StatusPreviewing {
			return ErrInvalidSessionState
		}
		stored, err := w.ImportRows(ctx, id)
		if err != nil {
			return err
		}
		rows, selected, err := decodeImportRows(stored)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.NeedsGeocoding {
				return ErrGeocodingInProgress
			}
		}
		if selection != nil {
			if len(selection) != len(rows) {
				return ErrInvalidSelection
			}
			selected = selection
		}
		if err := applySelectionPatch(selected, patch); err != nil {
			return err
		}
		result, err := createBatch(ctx, h.Kind, rows, selected, w)
		if err != nil {
			return err
		}
		if err = w.ClearImportRows(ctx, id); err != nil {
			return err
		}
		h.Status = StatusCommitted
		h.Result = result
		committed = CommittedImport{Kind: h.Kind, Result: result}
		record.Consumed = true
		data, err := json.Marshal(h)
		record.Data = data
		return err
	})
	if errors.Is(err, database.ErrNotFound) {
		return CommittedImport{}, ErrSessionNotFound
	}
	if err != nil {
		return CommittedImport{}, err
	}
	return committed, nil
}

func (s *Store) CancelContext(ctx context.Context, id string) (bool, error) {
	_, err := s.records.Load(ctx, "import", id, s.ttl)
	if errors.Is(err, database.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = s.records.Delete(ctx, "import", id)
	return err == nil, err
}

func (s *Store) durableWorker(ctx context.Context) {
	defer close(s.workerDone)
	const activeInterval = 250 * time.Millisecond
	delay := activeInterval
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.workerWake:
			delay = activeInterval
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		job, ok, err := s.durableJobs.Claim(ctx, newSessionID(), time.Minute)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Error("Claim job", "component", "import", "error", fmt.Sprint(err))
		}
		if ok && err == nil {
			if err = s.processJob(ctx, job); err != nil && !errors.Is(err, database.ErrNotFound) && !errors.Is(err, database.ErrWorkflowConflict) && ctx.Err() == nil {
				slog.Error("Process job", "component", "import", "error", fmt.Sprint(err))
			}
			delay = activeInterval
			if err == nil {
				timer.Reset(0)
			} else {
				timer.Reset(delay)
			}
		} else {
			timer.Reset(delay)
			delay = min(delay*2, geocoderIdleInterval)
		}
	}
}

const maxGeocodeRounds = 3

func (s *Store) processJob(ctx context.Context, job database.ImportJob) error {
	finished := false
	defer func() {
		if finished {
			return
		}
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err := s.durableJobs.Release(releaseCtx, job); err != nil {
			slog.Error("Release job", "component", "import", "error", fmt.Sprint(err))
		}
	}()
	workCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result *geocoding.GeocodingResult
	var err error
	if job.Attempts <= maxGeocodeRounds {
		result, err = s.geocoder.GeocodeWithRetry(workCtx, job.Address, geocodeMaxRetries)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if workCtx.Err() != nil {
		err = workCtx.Err()
	}
	if job.Attempts < maxGeocodeRounds {
		if workCtx.Err() != nil {
			return err
		}
		if failure, ok := errors.AsType[*geocoding.ErrGeocodingFailed](err); ok && failure.Retryable() {
			return err
		}
	}
	persistCtx, persistCancel := context.WithTimeout(ctx, 5*time.Second)
	defer persistCancel()
	failed := err != nil || result == nil || !validCoordinatePair(result.Coords.Lat, result.Coords.Lng)
	failureMessage := geocodeFailureMessage(err)
	stored, err := s.durableJobs.RowsByIndices(persistCtx, job.SessionID, job.Rows)
	if err != nil {
		return err
	}
	wanted := make(map[int]struct{}, len(job.Rows))
	for _, index := range job.Rows {
		if index < 0 {
			return errors.New("invalid geocode row index")
		}
		wanted[index] = struct{}{}
	}
	if len(stored) != len(job.Rows) || len(wanted) != len(job.Rows) {
		return errors.New("incomplete geocode rows")
	}
	updated := make([]database.ImportRow, 0, len(stored))
	for _, storedRow := range stored {
		index := storedRow.Index
		if _, ok := wanted[index]; !ok {
			return errors.New("unexpected geocode row index")
		}
		delete(wanted, index)
		var row Row
		if err = decodeImportRow(storedRow, &row); err != nil {
			return err
		}
		row.NeedsGeocoding = false
		if failed {
			row.addError(failureMessage)
		} else {
			row.Lat = result.Coords.Lat
			row.Lng = result.Coords.Lng
			row.GeocodedAt = time.Now()
			row.MatchedAddress = result.FormattedAddress
			row.AddressGuessed = result.Guessed
			row.HasCoordinates = true
		}
		data, err := json.Marshal(row)
		if err != nil {
			return err
		}
		updated = append(updated, database.ImportRow{Index: index, Data: data})
	}
	err = s.durableJobs.Finish(persistCtx, job, updated, failed)
	finished = err == nil
	return err
}
