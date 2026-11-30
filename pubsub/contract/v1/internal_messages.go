package contract

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// DeliveryJob is the payload of deliver.v1.<app>.push and deliver.v1.<app>.email
// (stream NOTIF_DELIVERY). The dispatcher publishes one job per user and
// channel; the push/email workers consume them. Wave 2a owns both ends.
type DeliveryJob struct {
	// EventID is the NotificationRequested.EventID this job came from.
	EventID string `json:"event_id"`
	AppID   string `json:"app_id"`
	UserID  string `json:"user_id"`
	// NotificationID is the inbox row (ULID) when the inbox channel was used;
	// empty otherwise.
	NotificationID string `json:"notification_id,omitempty"`
	// Tokens, when set, restricts a push job to those device tokens: the worker
	// republishes a job for the devices that failed transiently after others
	// succeeded, so the successful ones are not pushed twice.
	Tokens []string `json:"tokens,omitempty"`
	// Attempt counts such follow-up jobs (0 for the dispatcher's own job).
	Attempt   int            `json:"attempt,omitempty"`
	Channel   Channel        `json:"channel"`
	Type      string         `json:"type"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Data      map[string]any `json:"data,omitempty"`
	Priority  Priority       `json:"priority,omitempty"`
	Locale    string         `json:"locale,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// MsgID is the Nats-Msg-Id the dispatcher must set when publishing the job, so
// a redelivered NOTIF_EVENTS message cannot enqueue the same job twice inside
// the duplicate window: "<app_id>.<event_id>.<user>.<channel>", plus ".a<N>"
// for a follow-up job (Attempt > 0). The app scopes the id because JetStream
// deduplicates per stream.
func (j DeliveryJob) MsgID() string {
	id := j.AppID + "." + j.EventID + "." + EscapeToken(j.UserID) + "." + string(j.Channel)
	if j.Attempt > 0 {
		id += ".a" + strconv.Itoa(j.Attempt)
	}
	return id
}

// Subject returns the NOTIF_DELIVERY subject of the job's channel.
func (j DeliveryJob) Subject() (string, error) {
	switch j.Channel {
	case ChannelPush:
		return DeliverPushSubject(j.AppID), nil
	case ChannelEmail:
		return DeliverEmailSubject(j.AppID), nil
	default:
		return "", fmt.Errorf("channel %q has no delivery subject", j.Channel)
	}
}

// RealtimeMessage is the core-NATS payload of rt.<app>.user.<user_id> and
// rt.<app>.broadcast, and the data of the SSE event the gateway writes
// (SSE id = ID, SSE event = Type). It is fire-and-forget: a user who is offline
// reads the notification from the inbox instead.
type RealtimeMessage struct {
	// ID is the inbox notification id (ULID); empty for broadcasts that are not stored.
	ID        string         `json:"id,omitempty"`
	AppID     string         `json:"app_id"`
	Type      string         `json:"type"`
	Title     string         `json:"title,omitempty"`
	Body      string         `json:"body,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// DLQMessage is the payload of dlq.v1.<app>.<source>: the original message with
// the reason it was parked. Operators replay it by republishing Payload.
type DLQMessage struct {
	Source DLQSource `json:"source"`
	AppID  string    `json:"app_id"`
	// Subject is the subject the original message was received on.
	Subject string `json:"subject"`
	// Payload is the original message body, verbatim.
	Payload json.RawMessage `json:"payload"`
	// Reason is a short, safe description of the final failure.
	Reason string `json:"reason"`
	// Deliveries is how many times the message was delivered before it was parked.
	Deliveries uint64    `json:"deliveries"`
	FailedAt   time.Time `json:"failed_at"`
}
