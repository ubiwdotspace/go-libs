package contract

import (
	"encoding/json"
	"testing"
	"time"
)

func TestDeliveryJobMsgIDAndSubject(t *testing.T) {
	job := DeliveryJob{EventID: "e1", AppID: "roorca", UserID: "u.1", Channel: ChannelPush}
	if got := job.MsgID(); got != "roorca.e1.u=2E1.push" {
		t.Fatalf("MsgID = %q", got)
	}
	other := job
	other.AppID = "mauoi"
	if other.MsgID() == job.MsgID() {
		t.Fatal("two apps with the same event id must not share a Msg-Id")
	}
	job.Attempt = 2
	if got := job.MsgID(); got != "roorca.e1.u=2E1.push.a2" {
		t.Fatalf("MsgID with attempt = %q", got)
	}
	job.Attempt = 0
	if subject, err := job.Subject(); err != nil || subject != "deliver.v1.roorca.push" {
		t.Fatalf("Subject = %q, %v", subject, err)
	}
	job.Channel = ChannelEmail
	if subject, err := job.Subject(); err != nil || subject != "deliver.v1.roorca.email" {
		t.Fatalf("Subject = %q, %v", subject, err)
	}
	job.Channel = ChannelInbox
	if _, err := job.Subject(); err == nil {
		t.Fatal("inbox has no delivery subject")
	}
}

func TestInternalMessagesRoundTripJSON(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, v := range map[string]any{
		"job":      DeliveryJob{EventID: "e", AppID: "a", UserID: "u", Channel: ChannelPush, Type: "t", CreatedAt: now},
		"realtime": RealtimeMessage{ID: "01J", AppID: "a", Type: "t", CreatedAt: now},
		"dlq":      DLQMessage{Source: DLQEvents, AppID: "a", Subject: "notif.v1.a.requested", Payload: json.RawMessage(`{"x":1}`), Reason: "invalid", Deliveries: 5, FailedAt: now},
	} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !json.Valid(data) {
			t.Fatalf("%s: invalid JSON %s", name, data)
		}
	}
}
