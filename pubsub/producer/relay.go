package producer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	contract "github.com/ubiwdotspace/go-libs/pubsub/contract/v1"
)

// RelayOptions tunes a Relay. Zero values select the defaults.
type RelayOptions struct {
	// BatchSize is the number of rows claimed per transaction (default 100).
	BatchSize int
	// PollInterval is the idle wait between polls (default 1s).
	PollInterval time.Duration
	// ErrorBackoff is the wait after a failed poll (default 5s).
	ErrorBackoff time.Duration
	// PublishTimeout bounds one publish + PubAck (default 5s).
	PublishTimeout time.Duration
	// PurgeSentAfter deletes sent rows older than this (default 24h; negative disables).
	PurgeSentAfter time.Duration
	// Logger receives relay logs; defaults to slog.Default().
	Logger *slog.Logger
}

func (o RelayOptions) withDefaults() RelayOptions {
	if o.BatchSize <= 0 {
		o.BatchSize = 100
	}
	if o.PollInterval <= 0 {
		o.PollInterval = time.Second
	}
	if o.ErrorBackoff <= 0 {
		o.ErrorBackoff = 5 * time.Second
	}
	if o.PublishTimeout <= 0 {
		o.PublishTimeout = 5 * time.Second
	}
	if o.PurgeSentAfter == 0 {
		o.PurgeSentAfter = 24 * time.Hour
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return o
}

// Relay moves pending outbox rows to JetStream.
//
// Each poll runs one transaction: SELECT ... FOR UPDATE SKIP LOCKED claims a
// batch (so any number of relay replicas can run side by side), every row is
// published and PubAck'd, then the rows are marked sent and the transaction
// commits. If the process dies, or the mark-sent write fails, after a publish
// the transaction rolls back and the row is published again later; the repeated
// Nats-Msg-Id makes JetStream drop the copy while inside its duplicate window.
type Relay struct {
	db     *sql.DB
	outbox *Outbox
	pub    EventPublisher
	opts   RelayOptions
}

// NewRelay returns a Relay that reads outbox rows through db and publishes
// them with pub.
func NewRelay(db *sql.DB, outbox *Outbox, pub EventPublisher, opts RelayOptions) *Relay {
	return &Relay{db: db, outbox: outbox, pub: pub, opts: opts.withDefaults()}
}

// Run polls until ctx is cancelled and then returns nil.
func (r *Relay) Run(ctx context.Context) error {
	log := r.opts.Logger
	nextPurge := time.Now()
	for ctx.Err() == nil {
		sent, err := r.RunOnce(ctx)
		wait := r.opts.PollInterval
		switch {
		case err != nil && ctx.Err() == nil:
			log.Error("outbox relay poll failed", "table", r.outbox.table, "error", err)
			wait = r.opts.ErrorBackoff
		case sent >= r.opts.BatchSize:
			wait = 0 // more rows are probably waiting
		}
		if r.opts.PurgeSentAfter > 0 && time.Now().After(nextPurge) {
			nextPurge = time.Now().Add(10 * time.Minute)
			if _, err := r.outbox.PurgeSent(ctx, r.db, time.Now().Add(-r.opts.PurgeSentAfter)); err != nil && ctx.Err() == nil {
				log.Warn("outbox purge failed", "table", r.outbox.table, "error", err)
			}
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
	}
	return nil
}

type pendingRow struct {
	id      int64
	eventID string
	payload []byte
}

// RunOnce claims one batch, publishes it and marks the rows sent. It returns
// the number of rows marked sent. When a publish fails the rows published so
// far stay marked, the failure is recorded on the failing row and the error is
// returned; the remaining rows are retried on the next poll.
//
// The transaction (and its row locks) stays open across the network publishes;
// that is acceptable because a batch is at most BatchSize (100) rows, each publish
// is bounded by PublishTimeout (5s) and the batch stops at the first transient error.
func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin outbox transaction: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			r.opts.Logger.Warn("outbox rollback failed", "table", r.outbox.table, "error", err)
		}
	}()

	batch, err := r.claim(ctx, tx)
	if err != nil {
		return 0, err
	}

	sent := 0
	var publishErr error
	for _, row := range batch {
		if err := r.publishRow(ctx, row); err != nil {
			publishErr = err
			if recErr := r.recordFailure(ctx, tx, row, err); recErr != nil {
				return 0, errors.Join(err, recErr)
			}
			if errors.Is(err, contract.ErrInvalidEvent) {
				continue // permanent: parked via failed_at, keep going with the rest
			}
			break // transient (NATS down?): stop and retry later
		}
		if _, err := tx.ExecContext(ctx, "UPDATE "+r.outbox.table+" SET sent_at = NOW(), attempts = attempts + 1, last_error = NULL WHERE id = $1", row.id); err != nil {
			return 0, fmt.Errorf("mark outbox row %d sent: %w", row.id, err)
		}
		sent++
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit outbox transaction: %w", err)
	}
	committed = true
	return sent, publishErr
}

func (r *Relay) publishRow(ctx context.Context, row pendingRow) error {
	event, err := contract.Decode(row.payload)
	if err != nil {
		return err
	}
	pubCtx, cancel := context.WithTimeout(ctx, r.opts.PublishTimeout)
	defer cancel()
	ack, err := r.pub.Publish(pubCtx, event)
	if err != nil {
		return err
	}
	if ack.Duplicate {
		r.opts.Logger.Info("outbox event already in stream (deduplicated)", "event_id", row.eventID)
	}
	return nil
}

func (r *Relay) recordFailure(ctx context.Context, tx *sql.Tx, row pendingRow, cause error) error {
	msg := cause.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	query := "UPDATE " + r.outbox.table + " SET attempts = attempts + 1, last_error = $2 WHERE id = $1"
	if errors.Is(cause, contract.ErrInvalidEvent) {
		query = "UPDATE " + r.outbox.table + " SET attempts = attempts + 1, last_error = $2, failed_at = NOW() WHERE id = $1"
	}
	if _, err := tx.ExecContext(ctx, query, row.id, msg); err != nil {
		return fmt.Errorf("record outbox failure for row %d: %w", row.id, err)
	}
	return nil
}

// claim selects and locks the next batch of pending rows.
func (r *Relay) claim(ctx context.Context, tx *sql.Tx) (batch []pendingRow, err error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT id, event_id, payload FROM "+r.outbox.table+
			" WHERE sent_at IS NULL AND failed_at IS NULL ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED",
		r.opts.BatchSize)
	if err != nil {
		return nil, fmt.Errorf("claim outbox rows: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close outbox rows: %w", closeErr)
		}
	}()
	for rows.Next() {
		var row pendingRow
		var payload string
		if err := rows.Scan(&row.id, &row.eventID, &payload); err != nil {
			return nil, fmt.Errorf("scan outbox row: %w", err)
		}
		row.payload = []byte(payload)
		batch = append(batch, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read outbox rows: %w", err)
	}
	return batch, nil
}
