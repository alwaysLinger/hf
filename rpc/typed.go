package rpc

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hyperf/hf/discovery"
)

// Typed methods use explicit, required JSON fields. The order of fields also
// defines the positional PHP argument list. Nested records are always objects.
type contract struct {
	names  []string
	nested []*contract
}

var contracts sync.Map // reflect.Type -> immutable *contract
var fieldName = regexp.MustCompile(`^[A-Za-z_][a-zA-Z0-9_.-]*$`)
var customCodecs = [...]reflect.Type{
	reflect.TypeFor[json.Marshaler](), reflect.TypeFor[json.Unmarshaler](),
	reflect.TypeFor[encoding.TextMarshaler](), reflect.TypeFor[encoding.TextUnmarshaler](),
}

func describe(t reflect.Type) (*contract, error) {
	if c, ok := contracts.Load(t); ok {
		return c.(*contract), nil
	}
	for _, codec := range customCodecs {
		if reflect.PointerTo(t).Implements(codec) {
			return nil, fmt.Errorf("rpc: custom codec on %v", t)
		}
	}
	switch t.Kind() {
	case reflect.Struct:
	case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		if t == reflect.TypeFor[json.Number]() {
			return nil, errors.New("rpc: use a concrete numeric type")
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("rpc: unsupported contract field type %v", t)
	}
	c := new(contract)
	seen := map[string]bool{}
	for f := range t.Fields() {
		name := f.Tag.Get("json")
		if !f.IsExported() || f.Anonymous || !fieldName.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("rpc: %v.%s requires a unique explicit JSON name and exported non-embedded field", t, f.Name)
		}
		seen[name] = true
		sub, err := describe(f.Type)
		if err != nil {
			return nil, err
		}
		c.names = append(c.names, name)
		c.nested = append(c.nested, sub)
	}
	actual, _ := contracts.LoadOrStore(t, c)
	return actual.(*contract), nil
}

func signature[In, Out any]() (*contract, *contract, error) {
	in, err := describe(reflect.TypeFor[In]())
	if err != nil {
		return nil, nil, err
	}
	out, err := describe(reflect.TypeFor[Out]())
	if err != nil {
		return nil, nil, err
	}
	if in == nil || out == nil {
		return nil, nil, errors.New("rpc: typed methods require struct request and response")
	}
	return in, out, nil
}

// Decode into a fresh value so neither a partial reply nor an ambiguous field
// (including a differently cased or escaped duplicate) can reach application code.
func (c *contract) decode(raw json.RawMessage, dst reflect.Value, positional bool) bool {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return false
	}
	if c == nil {
		return json.Unmarshal(raw, dst.Addr().Interface()) == nil
	}
	var args []json.RawMessage
	var fields map[string]json.RawMessage
	if positional && raw[0] == '[' {
		if json.Unmarshal(raw, &args) != nil || len(args) != len(c.names) {
			return false
		}
	} else {
		var err error
		fields, err = Object(raw)
		if err != nil || len(fields) != len(c.names) {
			return false
		}
	}
	for i, name := range c.names {
		v := fields[name]
		if args != nil {
			v = args[i]
		}
		if !c.nested[i].decode(v, dst.Field(i), false) {
			return false
		}
	}
	return true
}

func (c *contract) validStrings(v reflect.Value) bool {
	if c == nil {
		return v.Kind() != reflect.String || utf8.ValidString(v.String())
	}
	for i, sub := range c.nested {
		if !sub.validStrings(v.Field(i)) {
			return false
		}
	}
	return true
}

// Register binds a typed method to the existing HTTP and TCP dispatcher.
// In and Out must be structs with distinct explicit JSON tags. Fields may be
// strings, booleans, numbers or nested value structs. All fields are required.
// Use Server.Handle for custom codecs, nullable values or variable shapes.
func Register[In, Out any](s *Server, method string, handler func(context.Context, In) (Out, error)) error {
	if s == nil || handler == nil || !utf8.ValidString(method) {
		return errors.New("rpc: invalid typed handler")
	}
	in, out, err := signature[In, Out]()
	if err != nil {
		return err
	}
	return s.Handle(method, func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req In
		if !in.decode(raw, reflect.ValueOf(&req).Elem(), true) {
			return nil, &Error{Code: InvalidParams, Message: "Invalid params"}
		}
		value, err := handler(ctx, req)
		if err != nil {
			return nil, err
		}
		if !out.validStrings(reflect.ValueOf(value)) {
			return nil, ErrProtocol
		}
		return value, nil
	})
}

// Invoke sends named parameters using the client's trace, deadline and retry
// policy. A result outside the declared contract returns ErrProtocol and zero Out.
func Invoke[In, Out any](ctx context.Context, client *Client, method string, input In, idempotent bool) (Out, error) {
	return invokeTyped[In, Out](ctx, client, method, input, idempotent, nil, nil)
}

// InvokeWithPool validates the same contract as Invoke and uses pool instead
// of client.Next on every attempt. The caller owns the non-nil pool. A nil
// backoff uses client.Policy.Backoff. Protocol errors are never retried.
// The pool's retry routing preference applies as in Client.CallWithPool.
func InvokeWithPool[In, Out any](ctx context.Context, client *Client, method string, input In, idempotent bool, pool *discovery.Pool, backoff func(int) time.Duration) (Out, error) {
	if pool == nil {
		var zero Out
		return zero, discovery.ErrInvalid
	}
	return invokeTyped[In, Out](ctx, client, method, input, idempotent, pool, backoff)
}

func invokeTyped[In, Out any](ctx context.Context, client *Client, method string, input In, idempotent bool, pool *discovery.Pool, backoff func(int) time.Duration) (Out, error) {
	var zero Out
	if client == nil || !utf8.ValidString(method) {
		return zero, errors.New("rpc: invalid typed client")
	}
	in, out, err := signature[In, Out]()
	if err != nil {
		return zero, err
	}
	if !in.validStrings(reflect.ValueOf(input)) {
		return zero, errors.New("rpc: invalid UTF-8 in request")
	}
	var value Out
	// Validate before the node report, span completion and circuit outcome.
	validate := func(result json.RawMessage) error {
		if !out.decode(result, reflect.ValueOf(&value).Elem(), false) {
			return ErrProtocol
		}
		return nil
	}
	_, err = client.invoke(ctx, Call{Method: method, Params: input, Idempotent: idempotent}, validate, pool, backoff)
	if err != nil {
		return zero, err
	}
	return value, nil
}
