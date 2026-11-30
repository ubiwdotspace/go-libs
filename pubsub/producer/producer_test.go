package producer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	contract "github.com/ubiwdotspace/go-libs/pubsub/contract/v1"
)

type fakeJS struct {
	msg  *nats.Msg
	opts []jetstream.PublishOpt
	ack  *jetstream.PubAck
	err  error
}

func (f *fakeJS) PublishMsg(_ context.Context, msg *nats.Msg, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	f.msg, f.opts = msg, opts
	return f.ack, f.err
}

func testEvent() contract.NotificationRequested {
	return contract.NotificationRequested{
		EventID: NewEventID(), AppID: "roorca", UserIDs: []string{"u1"}, Type: "order.shipped",
		OccurredAt: time.Now().UTC(),
	}
}

func TestPublishSendsValidatedEventToAppSubject(t *testing.T) {
	js := &fakeJS{ack: &jetstream.PubAck{Stream: contract.StreamEvents, Sequence: 7}}
	ev := testEvent()
	ack, err := NewPublisher(js).Publish(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	if ack.Stream != contract.StreamEvents || ack.Sequence != 7 || ack.Duplicate {
		t.Fatalf("unexpected ack: %+v", ack)
	}
	if js.msg.Subject != "notif.v1.roorca.requested" {
		t.Fatalf("subject = %q", js.msg.Subject)
	}
	if _, err := contract.Decode(js.msg.Data); err != nil {
		t.Fatalf("payload does not satisfy the contract: %v", err)
	}
	if len(js.opts) != 2 {
		t.Fatalf("expected msg id and expect-stream options, got %d", len(js.opts))
	}
}

func TestPublishRejectsInvalidEventWithoutPublishing(t *testing.T) {
	js := &fakeJS{}
	ev := testEvent()
	ev.UserIDs = nil
	if _, err := NewPublisher(js).Publish(context.Background(), ev); !errors.Is(err, contract.ErrInvalidEvent) {
		t.Fatalf("err = %v, want ErrInvalidEvent", err)
	}
	if js.msg != nil {
		t.Fatal("invalid event was published")
	}
}

func TestPublishWrapsTransportErrors(t *testing.T) {
	boom := errors.New("no responders")
	ev := testEvent()
	_, err := NewPublisher(&fakeJS{err: boom}).Publish(context.Background(), ev)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), ev.EventID) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewEventIDIsUnique(t *testing.T) {
	if a, b := NewEventID(), NewEventID(); a == b || len(a) != 36 {
		t.Fatalf("ids %q %q", a, b)
	}
}

func TestNewOutboxValidatesTableName(t *testing.T) {
	if o, err := NewOutbox(""); err != nil || o.Table() != DefaultOutboxTable {
		t.Fatalf("default table: %v %v", o, err)
	}
	for _, bad := range []string{"Robert; DROP TABLE x", "a-b", "public.outbox", "1abc", strings.Repeat("a", 60)} {
		if _, err := NewOutbox(bad); err == nil {
			t.Errorf("table %q accepted", bad)
		}
	}
}

func TestOutboxDDLMentionsTableAndPendingIndex(t *testing.T) {
	o, err := NewOutbox("roorca_outbox")
	if err != nil {
		t.Fatal(err)
	}
	ddl := o.DDL()
	for _, want := range []string{"CREATE TABLE IF NOT EXISTS roorca_outbox", "event_id   TEXT        NOT NULL UNIQUE",
		"CREATE INDEX IF NOT EXISTS roorca_outbox_pending_idx", "WHERE sent_at IS NULL"} {
		if !strings.Contains(ddl, want) {
			t.Errorf("DDL missing %q:\n%s", want, ddl)
		}
	}
	if !strings.Contains(o.DropDDL(), "DROP TABLE IF EXISTS roorca_outbox") {
		t.Errorf("DropDDL = %q", o.DropDDL())
	}
}

func TestRelayOptionsDefaults(t *testing.T) {
	o := RelayOptions{}.withDefaults()
	if o.BatchSize != 100 || o.PollInterval != time.Second || o.PublishTimeout != 5*time.Second ||
		o.PurgeSentAfter != 24*time.Hour || o.Logger == nil {
		t.Fatalf("unexpected defaults: %+v", o)
	}
	if got := (RelayOptions{PurgeSentAfter: -1}).withDefaults().PurgeSentAfter; got >= 0 {
		t.Fatalf("negative PurgeSentAfter must stay disabled, got %v", got)
	}
}
