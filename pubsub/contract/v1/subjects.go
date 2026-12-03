package contract

import (
	"fmt"
	"strings"
)

// JetStream stream names.
const (
	StreamEvents   = "NOTIF_EVENTS"
	StreamDelivery = "NOTIF_DELIVERY"
	StreamDLQ      = "NOTIF_DLQ"
)

// Durable pull consumer names.
const (
	ConsumerDispatcher = "dispatcher" // on NOTIF_EVENTS
	ConsumerPush       = "push"       // on NOTIF_DELIVERY, deliver.v1.*.push
	ConsumerEmail      = "email"      // on NOTIF_DELIVERY, deliver.v1.*.email
)

// BucketPresence is the KV bucket of live SSE sessions; key
// "<app>.<user>.<session>", value is the gateway pod id; TTL 60s (gateways
// refresh the key while the session is connected).
const BucketPresence = "presence"

// BucketStreamTickets holds the single-use tickets a client redeems to open an
// SSE stream. Key: hex SHA-256 of the ticket; value: a JSON object {app_id, user_id, topics?}; TTL
// 30s. The gateway creates tickets (POST /m2m/v1/{app_id}/stream-tickets) and
// deletes them on redemption.
const BucketStreamTickets = "stream_tickets"

// Stream subject filters.
const (
	SubjectEventsAll   = "notif.v1.*.requested"
	SubjectDeliverPush = "deliver.v1.*.push"
	SubjectDeliverMail = "deliver.v1.*.email"
	SubjectDLQAll      = "dlq.v1.>"
)

// DLQSource says which stage a dead-lettered message came from.
type DLQSource string

const (
	DLQEvents DLQSource = "events" // dispatcher gave up on a NotificationRequested
	DLQPush   DLQSource = "push"
	DLQEmail  DLQSource = "email"
)

// EventsSubject is where an app publishes NotificationRequested: notif.v1.<app>.requested.
func EventsSubject(appID string) string { return "notif.v1." + appID + ".requested" }

// ProducerPermission is the publish permission to grant an app's producer user.
func ProducerPermission(appID string) string { return "notif.v1." + appID + ".>" }

// DeliverPushSubject carries push delivery jobs: deliver.v1.<app>.push.
func DeliverPushSubject(appID string) string { return "deliver.v1." + appID + ".push" }

// DeliverEmailSubject carries email delivery jobs: deliver.v1.<app>.email.
func DeliverEmailSubject(appID string) string { return "deliver.v1." + appID + ".email" }

// DLQSubject is where a failed message is parked: dlq.v1.<app>.<source>.
func DLQSubject(appID string, source DLQSource) string {
	return "dlq.v1." + appID + "." + string(source)
}

// RealtimeUserSubject is the core-NATS (no persistence) subject a gateway pod
// subscribes to for each connected user: rt.<app>.user.<user_id>.
func RealtimeUserSubject(appID, userID string) string {
	return "rt." + appID + ".user." + EscapeToken(userID)
}

// RealtimeBroadcastSubject reaches every connected session of an app: rt.<app>.broadcast.
func RealtimeBroadcastSubject(appID string) string { return "rt." + appID + ".broadcast" }

// RealtimeTopicSubject reaches every session whose stream ticket named the
// topic: rt.<app>.topic.<topic>. The topic must satisfy ValidTopic (dots are
// kept, so it is several subject tokens; there are no wildcards).
func RealtimeTopicSubject(appID, topic string) string { return "rt." + appID + ".topic." + topic }

// PresenceKey is the KV key of one SSE session: <app>.<user>.<session>.
func PresenceKey(appID, userID, sessionID string) string {
	return appID + "." + EscapeToken(userID) + "." + EscapeToken(sessionID)
}

// PresenceUserFilter matches every session of one user in a KV watch: <app>.<user>.*.
func PresenceUserFilter(appID, userID string) string {
	return appID + "." + EscapeToken(userID) + ".*"
}

// PresenceAppFilter matches every session of an app: <app>.>.
func PresenceAppFilter(appID string) string { return appID + ".>" }

const hexDigits = "0123456789ABCDEF"

// EscapeToken makes an opaque identifier safe as one NATS subject token and as
// part of a KV key. Letters, digits, '-' and '_' pass through; every other byte
// (including '.', '*', '>', '=' and whitespace) becomes "=XX" (uppercase hex).
// '=' is used because it is legal in both subjects and KV keys, unlike '%'.
func EscapeToken(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('=')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}
	return b.String()
}

// UnescapeToken reverses EscapeToken.
func UnescapeToken(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '=' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", fmt.Errorf("truncated escape in %q", s)
		}
		hi, lo := hexVal(s[i+1]), hexVal(s[i+2])
		if hi < 0 || lo < 0 {
			return "", fmt.Errorf("invalid escape in %q", s)
		}
		b.WriteByte(byte(hi<<4 | lo))
		i += 2
	}
	return b.String(), nil
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
