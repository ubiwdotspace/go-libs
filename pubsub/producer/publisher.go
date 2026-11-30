// Package producer is the SDK producer services (for example roorca-be) embed
// to send notifications through pubsub.
//
// Two layers:
//   - Publisher publishes one NotificationRequested to JetStream with
//     Nats-Msg-Id = <app_id>.<event_id> and waits for the PubAck.
//   - Outbox + Relay give transactional delivery: Enqueue the event in the same
//     database transaction as the business row, and run a Relay (any number of
//     replicas) that publishes pending rows and marks them sent.
//
// Delivery is at-least-once from the outbox and exactly-once into the stream
// inside JetStream's duplicate window (2 minutes), because every publish of the
// same event carries the same Nats-Msg-Id. Consumers must still treat event_id
// as an idempotency key.
package producer

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	contract "github.com/ubiwdotspace/go-libs/pubsub/contract/v1"
)

// JetStream is the subset of jetstream.JetStream the producer needs; the value
// returned by jetstream.New satisfies it.
type JetStream interface {
	PublishMsg(ctx context.Context, msg *nats.Msg, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error)
}

// Ack is the stream's acknowledgement of a published event.
type Ack struct {
	Stream   string
	Sequence uint64
	// Duplicate is true when JetStream recognised the event_id inside the
	// duplicate window and dropped the new copy.
	Duplicate bool
}

// EventPublisher publishes events; *Publisher implements it. The Relay depends
// on this interface so tests can inject failures.
type EventPublisher interface {
	Publish(ctx context.Context, event contract.NotificationRequested) (Ack, error)
}

// Publisher publishes NotificationRequested events to NOTIF_EVENTS.
type Publisher struct {
	js JetStream
}

// NewPublisher returns a Publisher over js.
func NewPublisher(js JetStream) *Publisher { return &Publisher{js: js} }

var _ EventPublisher = (*Publisher)(nil)

// NewEventID returns a new time-ordered event id (UUIDv7).
func NewEventID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}

// Publish validates event, publishes it to notif.v1.<app_id>.requested with the
// Nats-Msg-Id header set to <app_id>.<event_id>, and waits for the PubAck. Publishing the
// same event_id again inside the duplicate window succeeds with Ack.Duplicate set.
func (p *Publisher) Publish(ctx context.Context, event contract.NotificationRequested) (Ack, error) {
	payload, err := event.Encode()
	if err != nil {
		return Ack{}, err
	}
	msg := &nats.Msg{Subject: contract.EventsSubject(event.AppID), Data: payload, Header: nats.Header{}}
	ack, err := p.js.PublishMsg(ctx, msg,
		jetstream.WithMsgID(event.MsgID()),
		jetstream.WithExpectStream(contract.StreamEvents),
	)
	if err != nil {
		return Ack{}, fmt.Errorf("publish event %s: %w", event.EventID, err)
	}
	if ack == nil {
		return Ack{}, errors.New("publish event " + event.EventID + ": empty ack")
	}
	return Ack{Stream: ack.Stream, Sequence: ack.Sequence, Duplicate: ack.Duplicate}, nil
}
