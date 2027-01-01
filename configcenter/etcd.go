package configcenter

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

// Etcd uses the v3 HTTP/JSON gateway. Fetch reads Key. Prefix returns a
// single, consistent range for callers applying several keys atomically.
type Etcd struct {
	URL, Key string
	Client   *http.Client
}

type reply struct {
	Header struct{ Revision string }
	ID     string
	TTL    string
	More   bool
	Count  json.RawMessage
	KVs    []struct {
		Key, Value []byte
		Revision   string `json:"mod_revision"`
	}
}

func (e Etcd) post(ctx context.Context, route string, payload any) (reply, error) {
	var out reply
	b, err := request(ctx, e.Client, e.URL, "/v3/"+route, nil, payload, 10*time.Second)
	if err != nil {
		return out, err
	}
	if json.Unmarshal(b, &out) != nil || out.Header.Revision == "" || out.More {
		return out, ErrInvalid
	}
	return out, nil
}
func (e Etcd) Fetch(ctx context.Context) (Snapshot, error) {
	if e.Key == "" {
		return Snapshot{}, ErrInvalid
	}
	r, err := e.post(ctx, "kv/range", map[string][]byte{"key": []byte(e.Key)})
	if err != nil {
		return Snapshot{}, err
	}
	if len(r.KVs) == 0 {
		return Snapshot{}, ErrNotFound
	}
	if len(r.KVs) != 1 || string(r.KVs[0].Key) != e.Key || r.KVs[0].Revision == "" {
		return Snapshot{}, ErrInvalid
	}
	return Snapshot{r.KVs[0].Revision, r.KVs[0].Value}, nil
}

// Prefix reads at most 1000 keys in one request. A complete empty range
// succeeds. A truncated or oversized range, duplicate keys or a reported
// count that differs from the number of rows return nil and ErrInvalid.
func (e Etcd) Prefix(ctx context.Context, prefix string) (map[string]Snapshot, error) {
	if prefix == "" {
		return nil, ErrInvalid
	}
	end := []byte(prefix)
	for len(end) > 0 && end[len(end)-1] == 255 {
		end = end[:len(end)-1]
	}
	if len(end) == 0 {
		end = []byte{0}
	} else {
		end[len(end)-1]++
	}
	const limit = 1000
	r, err := e.post(ctx, "kv/range", map[string]any{"key": []byte(prefix), "range_end": end, "limit": strconv.Itoa(limit)})
	if err != nil {
		return nil, err
	}
	if len(r.KVs) > limit {
		return nil, ErrInvalid
	}
	if r.Count != nil {
		// The JSON gateway encodes int64 as a string and may omit zero.
		var count json.Number
		if json.Unmarshal(r.Count, &count) != nil || count.String() != strconv.Itoa(len(r.KVs)) {
			return nil, ErrInvalid
		}
	}
	out := make(map[string]Snapshot, len(r.KVs))
	for _, row := range r.KVs {
		if !bytes.HasPrefix(row.Key, []byte(prefix)) || row.Revision == "" {
			return nil, ErrInvalid
		}
		out[string(row.Key)] = Snapshot{row.Revision, row.Value}
	}
	if len(out) != len(r.KVs) {
		return nil, ErrInvalid
	}
	return out, nil
}

// Grant requests a new lease. Always use the returned ID, never a float.
func (e Etcd) Grant(ctx context.Context, seconds int64) (int64, error) {
	if seconds <= 0 {
		return 0, ErrInvalid
	}
	r, err := e.post(ctx, "lease/grant", map[string]string{"TTL": strconv.FormatInt(seconds, 10)})
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(r.ID, 10, 64)
	if err != nil || id == 0 {
		return 0, ErrInvalid
	}
	return id, nil
}

// Put writes Key. Zero lease creates a persistent value. The server may have
// committed the change even when the caller times out.
func (e Etcd) Put(ctx context.Context, data []byte, lease int64) error {
	if e.Key == "" {
		return ErrInvalid
	}
	_, err := e.post(ctx, "kv/put", map[string]any{"key": []byte(e.Key), "value": data, "lease": strconv.FormatInt(lease, 10)})
	return err
}

func (e Etcd) Revoke(ctx context.Context, lease int64) error {
	if lease == 0 {
		return ErrInvalid
	}
	_, err := e.post(ctx, "lease/revoke", map[string]string{"ID": strconv.FormatInt(lease, 10)})
	return err
}
