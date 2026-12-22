package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mfalme0/stack-trace-backend/internal/platform"
)

type Event struct {
	ID            uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     platform.OutboxEventType
	Payload       platform.JSONB
	CreatedAt     time.Time
	ProcessedAt   *time.Time
	Attempts      int
	NextAttemptAt time.Time
}

type Outbox struct {
	pool *pgxpool.Pool
}

func NewOutbox(pool *pgxpool.Pool) *Outbox {
	return &Outbox{pool: pool}
}

func (o *Outbox) AddEvent(ctx context.Context, tx pgx.Tx, aggregateType string, aggregateID uuid.UUID, eventType platform.OutboxEventType, payload platform.JSONB) error {
	eventID := uuid.New()
	now := time.Now().UTC()

	query := `
		INSERT INTO outbox_events (id, aggregate_type, aggregate_id, event_type, payload, created_at, next_attempt_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}

	_, err = tx.Exec(ctx, query, eventID, aggregateType, aggregateID, eventType, payloadBytes, now, now)
	if err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}

	return nil
}

func (o *Outbox) AddEventNoTx(ctx context.Context, aggregateType string, aggregateID uuid.UUID, eventType platform.OutboxEventType, payload platform.JSONB) error {
	return o.AddEvent(ctx, nil, aggregateType, aggregateID, eventType, payload)
}

func (o *Outbox) GetPendingEvents(ctx context.Context, limit int) ([]Event, error) {
	query := `
		SELECT id, aggregate_type, aggregate_id, event_type, payload, created_at, processed_at, attempts, next_attempt_at
		FROM outbox_events
		WHERE processed_at IS NULL
		AND next_attempt_at <= NOW()
		AND attempts < 10
		ORDER BY created_at
		LIMIT $1
		FOR UPDATE SKIP LOCKED
	`

	rows, err := o.pool.Query(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("query pending events: %w", err)
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		var e Event
		var payloadBytes []byte
		if err := rows.Scan(&e.ID, &e.AggregateType, &e.AggregateID, &e.EventType, &payloadBytes, &e.CreatedAt, &e.ProcessedAt, &e.Attempts, &e.NextAttemptAt); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		if err := json.Unmarshal(payloadBytes, &e.Payload); err != nil {
			return nil, fmt.Errorf("unmarshal payload: %w", err)
		}
		events = append(events, e)
	}

	return events, rows.Err()
}

func (o *Outbox) MarkProcessed(ctx context.Context, eventID uuid.UUID) error {
	query := `
		UPDATE outbox_events
		SET processed_at = NOW()
		WHERE id = $1
	`
	_, err := o.pool.Exec(ctx, query, eventID)
	return err
}

func (o *Outbox) MarkFailed(ctx context.Context, eventID uuid.UUID) error {
	query := `
		UPDATE outbox_events
		SET attempts = attempts + 1,
		    next_attempt_at = NOW() + (interval '1 minute' * attempts * attempts)
		WHERE id = $1
	`
	_, err := o.pool.Exec(ctx, query, eventID)
	return err
}

type EventHandler func(ctx context.Context, event Event) error

func (o *Outbox) ProcessEvents(ctx context.Context, handler EventHandler, batchSize int) error {
	events, err := o.GetPendingEvents(ctx, batchSize)
	if err != nil {
		return err
	}

	for _, event := range events {
		if err := handler(ctx, event); err != nil {
			if markErr := o.MarkFailed(ctx, event.ID); markErr != nil {
				return fmt.Errorf("handler error: %v, mark failed error: %w", err, markErr)
			}
			continue
		}
		if err := o.MarkProcessed(ctx, event.ID); err != nil {
			return fmt.Errorf("mark processed: %w", err)
		}
	}

	return nil
}

func (o *Outbox) RunProcessor(ctx context.Context, handler EventHandler, batchSize int, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := o.ProcessEvents(ctx, handler, batchSize); err != nil {
				return err
			}
		}
	}
}

func WithTransaction(ctx context.Context, pool *pgxpool.Pool, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			tx.Rollback(ctx)
			panic(p)
		}
	}()

	if err := fn(ctx, tx); err != nil {
		if rbErr := tx.Rollback(ctx); rbErr != nil {
			return fmt.Errorf("rollback: %v, original error: %w", rbErr, err)
		}
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

type TxWithOutbox struct {
	pgx.Tx
	outbox *Outbox
}

func (o *Outbox) BeginTx(ctx context.Context) (*TxWithOutbox, error) {
	tx, err := o.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &TxWithOutbox{Tx: tx, outbox: o}, nil
}

func (tx *TxWithOutbox) AddEvent(ctx context.Context, aggregateType string, aggregateID uuid.UUID, eventType platform.OutboxEventType, payload platform.JSONB) error {
	return tx.outbox.AddEvent(ctx, tx.Tx, aggregateType, aggregateID, eventType, payload)
}

func (tx *TxWithOutbox) Commit(ctx context.Context) error {
	return tx.Tx.Commit(ctx)
}

func (tx *TxWithOutbox) Rollback(ctx context.Context) error {
	return tx.Tx.Rollback(ctx)
}