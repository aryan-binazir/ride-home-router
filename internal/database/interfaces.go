package database

import (
	"context"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/models"
)

type BatchUpsertResult struct {
	Created int
	Updated int
}

type DataStore interface {
	Close() error
	HealthCheck(ctx context.Context) error
	ReadinessCheck(ctx context.Context) error
	Participants() ParticipantRepository
	Drivers() DriverRepository
	Settings() SettingsRepository
	ActivityLocations() ActivityLocationRepository
	OrganizationVehicles() OrganizationVehicleRepository
	Events() EventRepository
	RouteCalculations() RouteCalculationRepository
	RouteFeedback() RouteFeedbackRepository
	DistanceCache() DistanceCacheRepository
	Labels() LabelRepository
}

type RouteCalculationRepository interface {
	Record(ctx context.Context) error
	// List returns the most recent active days in the time zone of the exclusive cutoff.
	List(ctx context.Context, before time.Time, days int) ([]time.Time, error)
}

type RouteFeedbackRepository interface {
	Create(ctx context.Context, record *models.RouteFeedbackRecord) error
}

type ParticipantRepository interface {
	// UpdateCoordinates refuses to attach a lookup to an address edited while it ran.
	UpdateCoordinates(ctx context.Context, id int64, address string, coords models.Coordinates, geocodedAt time.Time) error
	List(ctx context.Context, search string) ([]models.Participant, error)
	// ListPage returns one page of live matches ordered by name then ID, and the number of matches.
	// A non-empty labelIDs keeps rows carrying any of those labels. A negative offset reads the first
	// page; an offset at or past the end reads the last one.
	ListPage(ctx context.Context, search string, labelIDs []int64, limit, offset int) ([]models.Participant, int, error)
	// ListIDs returns the IDs of every row ListPage matches, in no particular order.
	ListIDs(ctx context.Context, search string, labelIDs []int64) ([]int64, error)
	ListDeleted(ctx context.Context) ([]models.Participant, error)
	GetByID(ctx context.Context, id int64) (*models.Participant, error)
	GetByIDs(ctx context.Context, ids []int64) ([]models.Participant, error)
	Create(ctx context.Context, p *models.Participant) (*models.Participant, error)
	// UpsertBatch is atomic. Rows whose name+address key matches an existing
	// entry update that entry instead of creating a second one.
	UpsertBatch(ctx context.Context, participants []*models.Participant) (BatchUpsertResult, error)
	CreateWithLabels(ctx context.Context, p *models.Participant, labelIDs []int64) (*models.Participant, error)
	// CreateManualWithLabels atomically rejects a live RosterKey match with ErrDuplicate.
	CreateManualWithLabels(ctx context.Context, p *models.Participant, labelIDs []int64) (*models.Participant, error)
	Update(ctx context.Context, p *models.Participant) (*models.Participant, error)
	UpdateWithLabels(ctx context.Context, p *models.Participant, labelIDs []int64) (*models.Participant, error)
	Delete(ctx context.Context, id int64) error
	Restore(ctx context.Context, id int64) error
}

type DriverRepository interface {
	// UpdateCoordinates refuses to attach a lookup to an address edited while it ran.
	UpdateCoordinates(ctx context.Context, id int64, address string, coords models.Coordinates, geocodedAt time.Time) error
	List(ctx context.Context, search string) ([]models.Driver, error)
	// ListPage returns one page of live matches ordered by name then ID, and the number of matches.
	// A non-empty labelIDs keeps rows carrying any of those labels. A negative offset reads the first
	// page; an offset at or past the end reads the last one.
	ListPage(ctx context.Context, search string, labelIDs []int64, limit, offset int) ([]models.Driver, int, error)
	// ListIDs returns the IDs of every row ListPage matches, in no particular order.
	ListIDs(ctx context.Context, search string, labelIDs []int64) ([]int64, error)
	ListDeleted(ctx context.Context) ([]models.Driver, error)
	GetByID(ctx context.Context, id int64) (*models.Driver, error)
	GetByIDs(ctx context.Context, ids []int64) ([]models.Driver, error)
	Create(ctx context.Context, d *models.Driver) (*models.Driver, error)
	// UpsertBatch is atomic. Rows whose name+address key matches an existing
	// entry update that entry instead of creating a second one.
	UpsertBatch(ctx context.Context, drivers []*models.Driver) (BatchUpsertResult, error)
	CreateWithLabels(ctx context.Context, d *models.Driver, labelIDs []int64) (*models.Driver, error)
	// CreateManualWithLabels atomically rejects a live RosterKey match with ErrDuplicate.
	CreateManualWithLabels(ctx context.Context, d *models.Driver, labelIDs []int64) (*models.Driver, error)
	Update(ctx context.Context, d *models.Driver) (*models.Driver, error)
	UpdateWithLabels(ctx context.Context, d *models.Driver, labelIDs []int64) (*models.Driver, error)
	Delete(ctx context.Context, id int64) error
	Restore(ctx context.Context, id int64) error
}

type LabelRepository interface {
	List(ctx context.Context) ([]models.Label, error)
	GetByID(ctx context.Context, id int64) (*models.Label, error)
	GetByIDs(ctx context.Context, ids []int64) ([]models.Label, error)
	Create(ctx context.Context, label *models.Label) (*models.Label, error)
	Update(ctx context.Context, label *models.Label) (*models.Label, error)
	Delete(ctx context.Context, id int64) error
	ListLabelsForParticipant(ctx context.Context, participantID int64) ([]models.Label, error)
	ListLabelsForDriver(ctx context.Context, driverID int64) ([]models.Label, error)
	SetLabelsForParticipant(ctx context.Context, participantID int64, labelIDs []int64) error
	SetLabelsForDriver(ctx context.Context, driverID int64, labelIDs []int64) error
	AddLabelToParticipants(ctx context.Context, labelID int64, participantIDs []int64) error
	RemoveLabelFromParticipants(ctx context.Context, labelID int64, participantIDs []int64) error
	AddLabelToDrivers(ctx context.Context, labelID int64, driverIDs []int64) error
	RemoveLabelFromDrivers(ctx context.Context, labelID int64, driverIDs []int64) error
	ListLabelIDsForParticipants(ctx context.Context) (map[int64][]int64, error)
	ListLabelIDsForDrivers(ctx context.Context) (map[int64][]int64, error)
	ListLabelIDsForParticipantIDs(ctx context.Context, participantIDs []int64) (map[int64][]int64, error)
	ListLabelIDsForDriverIDs(ctx context.Context, driverIDs []int64) (map[int64][]int64, error)
}

type SettingsPatch struct {
	SelectedActivityLocationID *int64
	UseMiles                   bool // Omission means false, matching settings JSON and checkbox forms.
	SMEEmail                   *string
	CollectReviewerNotes       *bool
}

type SettingsRepository interface {
	GoogleMapsKey(ctx context.Context) (string, error)
	GoogleMapsKeyConfigured(ctx context.Context) (bool, error)
	SetGoogleMapsKey(ctx context.Context, key string) error
	DeleteGoogleMapsKey(ctx context.Context) error
	Get(ctx context.Context) (*models.Settings, error)
	Update(ctx context.Context, s *models.Settings) error
	Patch(ctx context.Context, patch SettingsPatch) (*models.Settings, error)
}

type ActivityLocationRepository interface {
	// UpdateCoordinates refuses to attach a lookup to an address edited while it ran.
	UpdateCoordinates(ctx context.Context, id int64, address string, coords models.Coordinates, geocodedAt time.Time) error
	List(ctx context.Context) ([]models.ActivityLocation, error)
	ListDeleted(ctx context.Context) ([]models.ActivityLocation, error)
	GetByID(ctx context.Context, id int64) (*models.ActivityLocation, error)
	Create(ctx context.Context, loc *models.ActivityLocation) (*models.ActivityLocation, error)
	Update(ctx context.Context, loc *models.ActivityLocation) (*models.ActivityLocation, error)
	Delete(ctx context.Context, id int64) error
	Restore(ctx context.Context, id int64) error
}

type OrganizationVehicleRepository interface {
	List(ctx context.Context) ([]models.OrganizationVehicle, error)
	GetByID(ctx context.Context, id int64) (*models.OrganizationVehicle, error)
	GetByIDs(ctx context.Context, ids []int64) ([]models.OrganizationVehicle, error)
	Create(ctx context.Context, v *models.OrganizationVehicle) (*models.OrganizationVehicle, error)
	Update(ctx context.Context, v *models.OrganizationVehicle) (*models.OrganizationVehicle, error)
	Delete(ctx context.Context, id int64) error
}

type EventRepository interface {
	List(ctx context.Context, limit, offset int) ([]models.Event, int, error)
	GetSummariesByEventIDs(ctx context.Context, eventIDs []int64) (map[int64]*models.EventSummary, error)
	GetByID(ctx context.Context, id int64) (*models.Event, []models.EventRoute, *models.EventSummary, error)
	Create(ctx context.Context, event *models.Event, routes []models.EventRoute, summary *models.EventSummary) (*models.Event, error)
	Delete(ctx context.Context, id int64) error
}

type DistanceCacheRepository interface {
	Get(ctx context.Context, origin, dest models.Coordinates) (*models.DistanceCacheEntry, error)
	GetBatch(ctx context.Context, pairs []models.DistancePair) (map[string]*models.DistanceCacheEntry, error)
	Set(ctx context.Context, entry *models.DistanceCacheEntry) error
	SetBatch(ctx context.Context, entries []models.DistanceCacheEntry) error
	Clear(ctx context.Context) error
}
