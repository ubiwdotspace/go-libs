package contract

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func validEvent() NotificationRequested {
	return NotificationRequested{
		EventID:    "01JABCDEF",
		AppID:      "roorca",
		UserIDs:    []string{"u1", "u2"},
		Type:       "order.shipped",
		Data:       map[string]any{"order": "o1"},
		Channels:   []Channel{ChannelInbox, ChannelPush},
		Priority:   PriorityHigh,
		Locale:     "vi-VN",
		OccurredAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func TestValidEventPassesTypedAndSchemaValidation(t *testing.T) {
	e := validEvent()
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEventJSON(e); err != nil {
		t.Fatal(err)
	}
	data, err := e.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.EventID != e.EventID || len(got.UserIDs) != 2 || !got.OccurredAt.Equal(e.OccurredAt) {
		t.Fatalf("round trip mismatch: %+v", got)
	}
}

func TestMinimalEventIsValid(t *testing.T) {
	e := NotificationRequested{EventID: "e", AppID: "a", UserIDs: []string{"u"}, Type: "t", OccurredAt: time.Now()}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEventJSON(e); err != nil {
		t.Fatal(err)
	}
	if e.EffectivePriority() != PriorityNormal {
		t.Fatalf("priority default = %q", e.EffectivePriority())
	}
}

func TestInvalidEventsAreRejectedByBothValidators(t *testing.T) {
	tests := map[string]func(*NotificationRequested){
		"empty event id":     func(e *NotificationRequested) { e.EventID = "" },
		"uppercase app":      func(e *NotificationRequested) { e.AppID = "RooRca" },
		"app with dot":       func(e *NotificationRequested) { e.AppID = "a.b" },
		"app wildcard":       func(e *NotificationRequested) { e.AppID = "*" },
		"no users":           func(e *NotificationRequested) { e.UserIDs = nil },
		"empty user":         func(e *NotificationRequested) { e.UserIDs = []string{""} },
		"duplicate users":    func(e *NotificationRequested) { e.UserIDs = []string{"u", "u"} },
		"bad type":           func(e *NotificationRequested) { e.Type = "Has Space" },
		"unknown channel":    func(e *NotificationRequested) { e.Channels = []Channel{"sms"} },
		"unknown priority":   func(e *NotificationRequested) { e.Priority = "urgent" },
		"long title":         func(e *NotificationRequested) { e.Title = strings.Repeat("x", MaxTitleLength+1) },
		"long body":          func(e *NotificationRequested) { e.Body = strings.Repeat("x", MaxBodyLength+1) },
		"missing occurredAt": func(e *NotificationRequested) { e.OccurredAt = time.Time{} },
		"no users no topics": func(e *NotificationRequested) { e.UserIDs, e.Topics = nil, nil },
		"topics with inbox":  func(e *NotificationRequested) { e.Topics = []string{"chat.vi"} },
		"topics no channels": func(e *NotificationRequested) { e.Topics, e.Channels = []string{"chat.vi"}, nil },
		"topics + push": func(e *NotificationRequested) {
			e.Topics, e.Channels = []string{"chat.vi"}, []Channel{ChannelRealtime, ChannelPush}
		},
		"uppercase topic": func(e *NotificationRequested) { e.Topics, e.Channels = []string{"Chat"}, []Channel{ChannelRealtime} },
		"wildcard topic":  func(e *NotificationRequested) { e.Topics, e.Channels = []string{"chat.*"}, []Channel{ChannelRealtime} },
		"five token topic": func(e *NotificationRequested) {
			e.Topics, e.Channels = []string{"a.b.c.d.e"}, []Channel{ChannelRealtime}
		},
		"duplicate topics": func(e *NotificationRequested) {
			e.Topics, e.Channels = []string{"chat.vi", "chat.vi"}, []Channel{ChannelRealtime}
		},
		"too many topics": func(e *NotificationRequested) {
			e.Channels = []Channel{ChannelRealtime}
			for i := 0; i <= MaxTopicsPerEvent; i++ {
				e.Topics = append(e.Topics, "t"+strconv.Itoa(i))
			}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			e := validEvent()
			mutate(&e)
			if err := e.Validate(); !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("Validate() = %v, want ErrInvalidEvent", err)
			}
			// The zero time marshals to a valid RFC 3339 string, so only the
			// typed validator catches it; every other case must fail both.
			if name == "missing occurredAt" {
				return
			}
			if err := ValidateEventJSON(e); !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("ValidateEventJSON() = %v, want ErrInvalidEvent", err)
			}
		})
	}
}

func TestTopicOnlyEventIsValid(t *testing.T) {
	e := NotificationRequested{
		EventID: "e", AppID: "a", Topics: []string{"chat.vi", "room-1"}, Type: "chat.message",
		Channels: []Channel{ChannelRealtime}, OccurredAt: time.Now(),
	}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEventJSON(e); err != nil {
		t.Fatal(err)
	}
	e.UserIDs = []string{"u1"} // users and topics together
	data, err := e.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decode(data); err != nil || len(got.Topics) != 2 {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
}

func TestValidTopic(t *testing.T) {
	for topic, want := range map[string]bool{
		"chat": true, "chat.vi": true, "a.b.c.d": true, "a-b_c.9": true,
		"": false, "Chat": false, "chat.": false, ".chat": false, "a..b": false,
		"chat.*": false, "chat.>": false, "a.b.c.d.e": false, "-a": false,
		strings.Repeat("x", 33): false, strings.Repeat("x", 32): true,
	} {
		if got := ValidTopic(topic); got != want {
			t.Errorf("ValidTopic(%q) = %v, want %v", topic, got, want)
		}
	}
}

func TestValidateJSONRejectsUnknownFieldsAndGarbage(t *testing.T) {
	for name, doc := range map[string]string{
		"unknown field":           `{"event_id":"e","app_id":"a","user_ids":["u"],"type":"t","occurred_at":"2026-01-01T00:00:00Z","extra":1}`,
		"topics without channels": `{"event_id":"e","app_id":"a","topics":["chat.vi"],"type":"t","occurred_at":"2026-01-01T00:00:00Z"}`,
		"topics with inbox":       `{"event_id":"e","app_id":"a","topics":["chat.vi"],"channels":["inbox"],"type":"t","occurred_at":"2026-01-01T00:00:00Z"}`,
		"no users no topics":      `{"event_id":"e","app_id":"a","type":"t","occurred_at":"2026-01-01T00:00:00Z"}`,
		"missing field":           `{"event_id":"e","app_id":"a","user_ids":["u"],"type":"t"}`,
		"bad time":                `{"event_id":"e","app_id":"a","user_ids":["u"],"type":"t","occurred_at":"yesterday"}`,
		"not json":                `{`,
		"not object":              `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateJSON([]byte(doc)); !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf("ValidateJSON() = %v, want ErrInvalidEvent", err)
			}
			if _, err := Decode([]byte(doc)); !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf("Decode() = %v, want ErrInvalidEvent", err)
			}
		})
	}
}

func TestSchemaJSONIsACopy(t *testing.T) {
	a := SchemaJSON()
	a[0] = 'X'
	if SchemaJSON()[0] == 'X' {
		t.Fatal("SchemaJSON exposes the embedded slice")
	}
}

func TestSubjects(t *testing.T) {
	for got, want := range map[string]string{
		EventsSubject("roorca"):                          "notif.v1.roorca.requested",
		ProducerPermission("roorca"):                     "notif.v1.roorca.>",
		DeliverPushSubject("roorca"):                     "deliver.v1.roorca.push",
		DeliverEmailSubject("roorca"):                    "deliver.v1.roorca.email",
		DLQSubject("roorca", DLQPush):                    "dlq.v1.roorca.push",
		RealtimeBroadcastSubject("roorca"):               "rt.roorca.broadcast",
		RealtimeTopicSubject("roorca", "chat.vi"):        "rt.roorca.topic.chat.vi",
		RealtimeUserSubject("roorca", "u-1"):             "rt.roorca.user.u-1",
		RealtimeUserSubject("roorca", "a.b>c*"):          "rt.roorca.user.a=2Eb=3Ec=2A",
		PresenceKey("roorca", "u.1", "s 1"):              "roorca.u=2E1.s=201",
		PresenceUserFilter("roorca", "u1"):               "roorca.u1.*",
		PresenceAppFilter("roorca"):                      "roorca.>",
		RealtimeUserSubject("roorca", "name@example.vn"): "rt.roorca.user.name=40example=2Evn",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestEscapeTokenRoundTripsAndIsSubjectSafe(t *testing.T) {
	for _, in := range []string{"", "plain", "a.b", "x*y>z", "a=b", "tab\there", "ünï", "😀"} {
		esc := EscapeToken(in)
		if strings.ContainsAny(esc, ".*> \t") {
			t.Errorf("EscapeToken(%q) = %q contains a reserved character", in, esc)
		}
		got, err := UnescapeToken(esc)
		if err != nil || got != in {
			t.Errorf("round trip %q -> %q -> %q (%v)", in, esc, got, err)
		}
	}
	for _, bad := range []string{"=", "=4", "=ZZ"} {
		if _, err := UnescapeToken(bad); err == nil {
			t.Errorf("UnescapeToken(%q) succeeded", bad)
		}
	}
}
