// Package queue defines a transport-neutral job envelope and consumer contract.
// A successful handler return authorizes acknowledgment. Any other return must
// leave the delivery recoverable. Assume at-least-once delivery.
package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

type Message struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Generation uint64          `json:"generation,omitempty"` // Increments on explicit outbox replay.
	Payload    json.RawMessage `json:"payload"`
}
type Handler func(context.Context, Message) error
type Publisher interface {
	Publish(context.Context, Message) error
}

// Each driver supports one active consumer. Stop by cancelling Consume's
// context and waiting for it to return before closing the driver.
type Driver interface {
	Publisher
	Consume(context.Context, Handler) error
	Close() error
}

var ErrInvalid = errors.New("queue: invalid message")
var ErrClosed = errors.New("queue: closed")

func validKey(s string) bool {
	return s != "" && len(s) <= 255 && strings.TrimSpace(s) == s && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\n\r")
}
func (m Message) Validate() error {
	if !validKey(m.ID) || !validKey(m.Name) || !utf8.Valid(m.Payload) || !json.Valid(m.Payload) {
		return ErrInvalid
	}
	return nil
}
func NewMessage(id, name string, payload any) (Message, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return Message{}, err
	}
	m := Message{ID: id, Name: name, Payload: b}
	return m, m.Validate()
}
func Encode(m Message) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(m)
}
func Decode(raw []byte) (Message, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return Message{}, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return Message{}, ErrInvalid
	}
	var m Message
	var generation *uint64
	fields := map[string]any{"generation": &generation, "id": &m.ID, "name": &m.Name, "payload": &m.Payload}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return Message{}, ErrInvalid
		}
		k, ok := token.(string)
		if !ok || fields[k] == nil {
			return Message{}, fmt.Errorf("%w: unknown or duplicate field %v", ErrInvalid, token)
		}
		if err = d.Decode(fields[k]); err != nil {
			return Message{}, fmt.Errorf("%w: field %s", ErrInvalid, k)
		}
		delete(fields, k)
	}
	if _, omitted := fields["generation"]; !omitted {
		if generation == nil {
			return Message{}, ErrInvalid
		}
		m.Generation = *generation
	}
	delete(fields, "generation")
	if len(fields) > 0 {
		return Message{}, ErrInvalid
	}
	return m, m.Validate()
}
