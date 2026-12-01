package postgres

import (
	"context"
	"database/sql"

	"github.com/aryan-binazir/ride-home-router/internal/credentials"
	"github.com/aryan-binazir/ride-home-router/internal/database"
	"github.com/aryan-binazir/ride-home-router/internal/models"
)

type workflowWrites struct {
	db         *sql.DB
	tx         *sql.Tx
	dataCipher *credentials.Cipher
}

func (w workflowWrites) CreateEvent(ctx context.Context, e *models.Event, routes []models.EventRoute, summary *models.EventSummary) (*models.Event, error) {
	return createEventTx(ctx, w.tx, e, routes, summary)
}

func (w workflowWrites) UpsertParticipants(ctx context.Context, rows []*models.Participant) (database.BatchUpsertResult, error) {
	return (&participantRepository{db: w.db, cipher: w.dataCipher}).writes().upsertBatchTx(ctx, w.tx, rows)
}

func (w workflowWrites) UpsertDrivers(ctx context.Context, rows []*models.Driver) (database.BatchUpsertResult, error) {
	return (&driverRepository{db: w.db, cipher: w.dataCipher}).writes().upsertBatchTx(ctx, w.tx, rows)
}
