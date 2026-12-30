// Package jobwire identifies the destination and legacy envelope shared
// by traced producers and typed job registration.
package jobwire

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Keep the destination distinct so pre-version Workers reject traced jobs
// before passing their envelopes to a plain business decoder.
const Prefix = "hf.trace.v1."

func Name(destination string) string {
	return strings.TrimPrefix(destination, Prefix)
}

// Split recognizes the exact context/body object used before versioning.
// Payloads with other business keys or only one of the fields remain valid
// ordinary DTOs. Do not impose strict decoding on the inner business value.
func Split(data []byte) (meta, body json.RawMessage) {
	if !bytes.Contains(data, []byte(`"body"`)) && !bytes.Contains(data, []byte{'\\'}) {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != 2 {
		return nil, nil
	}
	meta, body = fields["context"], fields["body"]
	if len(meta) == 0 || meta[0] != '{' || len(body) == 0 {
		return nil, nil
	}
	return meta, body
}
