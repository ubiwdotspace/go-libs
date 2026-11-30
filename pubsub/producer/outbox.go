package producer

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"time"

	contract "github.com/ubiwdotspace/go-libs/pubsub/contract/v1"
)

// DefaultOutboxTable is the outbox table name used when none is chosen.
const DefaultOutboxTable = "pubsub_outbox"

var tablePattern = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,40}$`)

// Execer is satisfied by *sql.Tx, *sql.Conn and *sql.DB. Pass the *sql.Tx of the
// business transaction to Enqueue so the outbox row commits atomically with it.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Outbox describes the producer-side outbox table (PostgreSQL).
type Outbox struct {
	table string
}

// NewOutbox returns an Outbox for table (lower-case identifier; no schema
// qualification, use the connection's search_path). An empty name selects
// DefaultOutboxTable.
func NewOutbox(table string) (*Outbox, error) {
	if table == "" {
		table = DefaultOutboxTable
	}
	if !tablePattern.MatchString(table) {
		return nil, fmt.Errorf("outbox table %q must match %s", table, tablePattern)
	}
	return &Outbox{table: table}, nil
}

// Table returns the table name.
func (o *Outbox) Table() string { return o.table }

// DDL returns idempotent PostgreSQL statements that create the outbox table and
// its pending-rows index. Put them into the producer's own migration.
func (o *Outbox) DDL() string {
	return fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %[1]s (
    id         BIGSERIAL PRIMARY KEY,
    event_id   TEXT        NOT NULL UNIQUE,
    app_id     TEXT        NOT NULL,
    payload    JSONB       NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_at    TIMESTAMPTZ,
    failed_at  TIMESTAMPTZ,
    attempts   INTEGER     NOT NULL DEFAULT 0,
    last_error TEXT
);
CREATE INDEX IF NOT EXISTS %[1]s_pending_idx ON %[1]s (id) WHERE sent_at IS NULL AND failed_at IS NULL;
`, o.table)
}

// DropDDL returns the statement that removes the outbox table (for down migrations).
func (o *Outbox) DropDDL() string { return "DROP TABLE IF EXISTS " + o.table + ";\n" }

// Enqueue validates event and inserts it into the outbox using tx. Call it in
// the same transaction as the business write. Enqueueing the same event_id twice
// is a no-op.
func (o *Outbox) Enqueue(ctx context.Context, tx Execer, event contract.NotificationRequested) error {
	payload, err := event.Encode()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO "+o.table+" (event_id, app_id, payload) VALUES ($1, $2, $3::jsonb) ON CONFLICT (event_id) DO NOTHING",
		event.EventID, event.AppID, string(payload))
	if err != nil {
		return fmt.Errorf("enqueue event %s: %w", event.EventID, err)
	}
	return nil
}

// PurgeSent deletes rows that were sent before olderThan and returns how many.
func (o *Outbox) PurgeSent(ctx context.Context, db Execer, olderThan time.Time) (int64, error) {
	res, err := db.ExecContext(ctx, "DELETE FROM "+o.table+" WHERE sent_at IS NOT NULL AND sent_at < $1", olderThan)
	if err != nil {
		return 0, fmt.Errorf("purge sent outbox rows: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("purge sent outbox rows: %w", err)
	}
	return n, nil
}
