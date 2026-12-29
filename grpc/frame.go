package grpc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var ErrFrame = errors.New("grpc: expected exactly one uncompressed protobuf frame")
var ErrMessage = errors.New("grpc: invalid protobuf message")

func valid(m proto.Message) bool { return m != nil && m.ProtoReflect().IsValid() }

// Pack builds the five-byte Hyperf unary prefix for an uncompressed message.
// Use this only at a raw HTTP/2 boundary. grpc-go handles framing internally.
func Pack(m proto.Message) ([]byte, error) {
	if !valid(m) {
		return nil, ErrMessage
	}
	p, err := proto.MarshalOptions{Deterministic: true}.MarshalAppend(make([]byte, 5), m)
	if err != nil {
		return nil, err
	}
	if uint64(len(p)-5) > 1<<32-1 {
		return nil, ErrFrame
	}
	binary.BigEndian.PutUint32(p[1:5], uint32(len(p)-5))
	return p, nil
}

// Unpack rejects compression, truncation, extra bytes and oversized bodies.
// Bound the incoming HTTP body separately, before materializing it in memory.
func Unpack(p []byte, dst proto.Message, maxBytes int) error {
	if maxBytes == 0 {
		maxBytes = 4 << 20
	}
	if len(p) < 5 || p[0] != 0 || len(p)-5 > maxBytes || uint64(binary.BigEndian.Uint32(p[1:5])) != uint64(len(p)-5) {
		return ErrFrame
	}
	if !valid(dst) {
		return ErrMessage
	}
	tmp := dst.ProtoReflect().New().Interface()
	if err := proto.Unmarshal(p[5:], tmp); err != nil {
		return err
	}
	proto.Reset(dst)
	proto.Merge(dst, tmp)
	return nil
}

// MapResource converts a JSON-mappable model to the destination's protobuf
// JSON schema. Unknown fields are rejected and errors leave dst untouched.
// Provide decimal strings for 64-bit identifiers crossing JSON boundaries.
func MapResource(src any, dst proto.Message) error {
	if !valid(dst) {
		return ErrMessage
	}
	data, err := json.Marshal(src)
	if err != nil {
		return err
	}
	if bytes.Equal(data, []byte("null")) {
		return ErrMessage
	}
	tmp := dst.ProtoReflect().New().Interface()
	if err := protojson.Unmarshal(data, tmp); err != nil {
		return err
	}
	proto.Reset(dst)
	proto.Merge(dst, tmp)
	return nil
}
