// Package contract defines the versioned wire contract of the pubsub service:
// the NotificationRequested event producers publish, and every NATS subject,
// stream, consumer and KV name the service uses. It has no dependency on the
// rest of the module apart from a JSON Schema validator, so producer services
// (for example roorca-be) can import it directly.
//
// Breaking changes need a new package (contract/v2) and new subjects
// (notif.v2.*); additive optional fields stay in v1.
package contract
