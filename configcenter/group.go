package configcenter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// JSONPart names a required JSON object in a group. Names are case-sensitive
// and must match [A-Za-z][A-Za-z0-9_-]*.
type JSONPart struct {
	Name   string
	Source Source
}

var partName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// GroupJSON copies a nonempty list of uniquely named parts and borrows their
// sources. Each Fetch reads all parts in name order, without conditional reads
// or a cache. A failure stops the read and returns no partial snapshot.
// Invalid names, nil sources, non-object JSON and oversized groups return
// ErrInvalid. Other source errors are returned unchanged.
// A Center can apply the result as a unit, but remote reads are not transactional.
//
// The output is a JSON object of at most 4 MiB. The version is the SHA-256
// digest of the output bytes in lowercase hex. Child versions are ignored.
// Each object's original bytes are preserved, so whitespace or key order
// changes within a part may produce a new version.
func GroupJSON(parts ...JSONPart) (Source, error) {
	if len(parts) == 0 {
		return nil, ErrInvalid
	}
	// Reserve the punctuation, names and a minimal {} for each part.
	// The opening brace replaces the first comma.
	const framing = len(`,"":{}`)
	remaining := maxResponse - 1
	for _, p := range parts {
		if p.Source == nil || len(p.Name) > remaining-framing || !partName.MatchString(p.Name) {
			return nil, ErrInvalid
		}
		remaining -= len(p.Name) + framing
	}
	parts = slices.Clone(parts)
	slices.SortFunc(parts, func(a, b JSONPart) int { return strings.Compare(a.Name, b.Name) })
	for i := 1; i < len(parts); i++ {
		if parts[i-1].Name == parts[i].Name {
			return nil, ErrInvalid
		}
	}

	return SourceFunc(func(ctx context.Context) (Snapshot, error) {
		left := remaining
		data := []byte{'{'}
		for i, p := range parts {
			if err := ctx.Err(); err != nil {
				return Snapshot{}, err
			}
			s, err := p.Source.Fetch(ctx)
			if err != nil {
				return Snapshot{}, err
			}
			if len(s.Data) > left+2 || !utf8.Valid(s.Data) || !json.Valid(s.Data) ||
				!bytes.HasPrefix(bytes.TrimLeft(s.Data, " \r\n\t"), []byte("{")) {
				return Snapshot{}, ErrInvalid
			}
			left -= len(s.Data) - 2
			if i != 0 {
				data = append(data, ',')
			}
			// Valid names contain no characters requiring JSON escaping.
			data = append(data, '"')
			data = append(data, p.Name...)
			data = append(data, '"', ':')
			data = append(data, s.Data...)
		}
		data = append(data, '}')
		// An object at the decoder's depth limit cannot be nested further.
		if !json.Valid(data) {
			return Snapshot{}, ErrInvalid
		}
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		return Snapshot{Version: fmt.Sprintf("%x", sha256.Sum256(data)), Data: data}, nil
	}), nil
}
