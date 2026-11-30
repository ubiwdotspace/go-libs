package contract

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed notification_requested.schema.json
var notificationRequestedSchema []byte

// SchemaJSON returns the JSON Schema (draft 2020-12) of NotificationRequested,
// for documentation and for non-Go producers.
func SchemaJSON() []byte { return append([]byte(nil), notificationRequestedSchema...) }

var (
	schemaOnce     sync.Once
	compiledSchema *jsonschema.Schema
	schemaErr      error
)

func schema() (*jsonschema.Schema, error) {
	schemaOnce.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(notificationRequestedSchema))
		if err != nil {
			schemaErr = fmt.Errorf("parse embedded schema: %w", err)
			return
		}
		compiler := jsonschema.NewCompiler()
		compiler.AssertFormat()
		const url = "notification_requested.schema.json"
		if err := compiler.AddResource(url, doc); err != nil {
			schemaErr = fmt.Errorf("add embedded schema: %w", err)
			return
		}
		compiledSchema, schemaErr = compiler.Compile(url)
	})
	return compiledSchema, schemaErr
}

// ValidateJSON checks raw event JSON against the embedded JSON Schema. The
// error wraps ErrInvalidEvent and lists the violations.
func ValidateJSON(data []byte) error {
	s, err := schema()
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%w: malformed JSON: %v", ErrInvalidEvent, err)
	}
	if err := s.Validate(instance); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidEvent, strings.TrimSpace(err.Error()))
	}
	return nil
}

// ValidateEventJSON marshals e and validates it against the schema. It is mainly
// useful in producer tests to prove the Go type and the schema agree.
func ValidateEventJSON(e NotificationRequested) error {
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode notification event: %w", err)
	}
	return ValidateJSON(data)
}
