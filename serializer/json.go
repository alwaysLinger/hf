// Package serializer converts a single JSON document to and from typed values.
package serializer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

func Encode(value any) ([]byte, error) { return json.Marshal(value) }

// Decode rejects unknown struct fields, trailing documents and malformed UTF-8.
// Dynamic numbers stay json.Number. Use a pointer type if null is meaningful.
// Field name matching and duplicate keys otherwise follow encoding/json.
func Decode[T any](data []byte) (T, error) {
	var value, zero T
	if !utf8.Valid(data) {
		return zero, errors.New("serializer: invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil {
		return zero, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return zero, errors.New("serializer: expected one JSON value")
	}
	return value, nil
}
