package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Channel is a delivery channel a notification may be sent through.
type Channel string

const (
	// ChannelInbox stores the notification in the user's inbox (Postgres).
	ChannelInbox Channel = "inbox"
	// ChannelPush sends a mobile push (FCM).
	ChannelPush Channel = "push"
	// ChannelEmail sends an email.
	ChannelEmail Channel = "email"
	// ChannelRealtime fans the notification out to connected SSE sessions.
	ChannelRealtime Channel = "realtime"
)

// Priority hints how urgently a notification is delivered.
type Priority string

const (
	PriorityLow    Priority = "low"
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
)

// Limits enforced by Validate and by the JSON schema.
const (
	MaxIdentifier   = 128
	MaxTitleLength  = 200
	MaxBodyLength   = 4000
	MaxPayloadBytes = 64 * 1024
	// MaxTopicsPerEvent caps NotificationRequested.Topics.
	MaxTopicsPerEvent = 16
)

// NotificationRequested asks the service to notify one or more users of one app.
// It is the payload of subject notif.v1.<app_id>.requested.
type NotificationRequested struct {
	// EventID is the idempotency key. Together with the app it is sent as the
	// Nats-Msg-Id header ("<app_id>.<event_id>", see MsgID), so JetStream drops a
	// duplicate publish inside the duplicate window, and it
	// is stored with each notification: (app_id, event_id, user_id) is unique.
	EventID string `json:"event_id"`
	// AppID is the tenant. It must equal the app token in the publish subject.
	AppID string `json:"app_id"`
	// UserIDs are opaque user identifiers within AppID. Optional when Topics is set.
	UserIDs []string `json:"user_ids,omitempty"`
	// Topics are realtime topics (see ValidTopic) of AppID: the message is
	// published once per topic to every SSE session whose ticket named it. Topics
	// need Channels to be exactly ["realtime"] (no inbox rows, push or email).
	// An event needs UserIDs, Topics or both.
	Topics []string `json:"topics,omitempty"`
	// Type is the application-defined notification type, e.g. "order.shipped".
	// It selects templates and user preferences.
	Type string `json:"type"`
	// Data is the free-form payload (JSON object) passed to templates and clients.
	Data map[string]any `json:"data,omitempty"`
	// Channels limits delivery; empty means "the app's defaults for Type".
	Channels []Channel `json:"channels,omitempty"`
	// Priority defaults to PriorityNormal when empty.
	Priority Priority `json:"priority,omitempty"`
	// Locale (BCP 47, e.g. "vi-VN") selects the template; optional.
	Locale string `json:"locale,omitempty"`
	// Title and Body override the template when set; optional.
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	// OccurredAt is when the business event happened (RFC 3339).
	OccurredAt time.Time `json:"occurred_at"`
}

// ErrInvalidEvent is wrapped by every validation failure.
var ErrInvalidEvent = errors.New("invalid notification event")

var (
	// appIDPattern keeps AppID safe to embed as a NATS subject token and KV key part.
	appIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	typePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,127}$`)
	// topicPattern: 1..4 dot-separated tokens, no wildcards, so a topic is a
	// literal NATS subject suffix.
	topicPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}(\.[a-z0-9][a-z0-9_-]{0,31}){0,3}$`)
)

// ValidTopic reports whether topic is a legal realtime topic.
func ValidTopic(topic string) bool { return topicPattern.MatchString(topic) }

// ValidAppID reports whether id is a legal app_id.
func ValidAppID(id string) bool { return appIDPattern.MatchString(id) }

// Validate checks the event's invariants. It is the typed counterpart of
// ValidateJSON and is applied by the producer SDK before publishing and by the
// dispatcher after decoding.
func (e NotificationRequested) Validate() error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalidEvent, fmt.Sprintf(format, args...))
	}
	if e.EventID == "" || len(e.EventID) > MaxIdentifier {
		return fail("event_id must be 1..%d characters", MaxIdentifier)
	}
	if !ValidAppID(e.AppID) {
		return fail("app_id must match %s", appIDPattern)
	}
	if len(e.UserIDs) == 0 && len(e.Topics) == 0 {
		return fail("user_ids or topics must hold at least one entry")
	}
	seen := make(map[string]struct{}, len(e.UserIDs))
	for _, id := range e.UserIDs {
		if id == "" || len(id) > MaxIdentifier {
			return fail("user_ids entries must be 1..%d characters", MaxIdentifier)
		}
		if _, dup := seen[id]; dup {
			return fail("user_ids contains duplicate %q", id)
		}
		seen[id] = struct{}{}
	}
	if len(e.Topics) > MaxTopicsPerEvent {
		return fail("topics holds at most %d entries", MaxTopicsPerEvent)
	}
	seenTopics := make(map[string]struct{}, len(e.Topics))
	for _, topic := range e.Topics {
		if !ValidTopic(topic) {
			return fail("topics entry %q must match %s", topic, topicPattern)
		}
		if _, dup := seenTopics[topic]; dup {
			return fail("topics contains duplicate %q", topic)
		}
		seenTopics[topic] = struct{}{}
	}
	if len(e.Topics) > 0 && (len(e.Channels) != 1 || e.Channels[0] != ChannelRealtime) {
		return fail(`topics require channels to be exactly ["realtime"]`)
	}
	if !typePattern.MatchString(e.Type) {
		return fail("type must match %s", typePattern)
	}
	for _, ch := range e.Channels {
		switch ch {
		case ChannelInbox, ChannelPush, ChannelEmail, ChannelRealtime:
		default:
			return fail("unknown channel %q", ch)
		}
	}
	switch e.Priority {
	case "", PriorityLow, PriorityNormal, PriorityHigh:
	default:
		return fail("unknown priority %q", e.Priority)
	}
	if len(e.Locale) > 35 {
		return fail("locale is too long")
	}
	if len([]rune(e.Title)) > MaxTitleLength || len([]rune(e.Body)) > MaxBodyLength {
		return fail("title/body exceed %d/%d characters", MaxTitleLength, MaxBodyLength)
	}
	if e.OccurredAt.IsZero() {
		return fail("occurred_at is required")
	}
	return nil
}

// MsgID is the Nats-Msg-Id of the event: "<app_id>.<event_id>". JetStream
// deduplicates per stream, so the id is scoped by app; two apps may reuse the
// same event_id.
func (e NotificationRequested) MsgID() string { return e.AppID + "." + e.EventID }

// EffectivePriority returns Priority, defaulting to PriorityNormal.
func (e NotificationRequested) EffectivePriority() Priority {
	if e.Priority == "" {
		return PriorityNormal
	}
	return e.Priority
}

// Encode validates the event and returns its JSON wire form.
func (e NotificationRequested) Encode() ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("encode notification event: %w", err)
	}
	if len(data) > MaxPayloadBytes {
		return nil, fmt.Errorf("%w: payload is %d bytes, limit %d", ErrInvalidEvent, len(data), MaxPayloadBytes)
	}
	return data, nil
}

// Decode parses and validates the wire form (schema first, then typed rules).
func Decode(data []byte) (NotificationRequested, error) {
	if err := ValidateJSON(data); err != nil {
		return NotificationRequested{}, err
	}
	var e NotificationRequested
	if err := json.Unmarshal(data, &e); err != nil {
		return NotificationRequested{}, fmt.Errorf("%w: %v", ErrInvalidEvent, err)
	}
	if err := e.Validate(); err != nil {
		return NotificationRequested{}, err
	}
	return e, nil
}

// Channels lists every channel an event may name.
func Channels() []Channel {
	return []Channel{ChannelInbox, ChannelPush, ChannelEmail, ChannelRealtime}
}
