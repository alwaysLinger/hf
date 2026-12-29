// Package elasticsearch implements a small versioned indexing and query API.
package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type Client struct {
	endpoint string
	client   *http.Client
	owned    bool
}

// New accepts a trusted base URL and an optional shared client (for TLS or auth).
// Close only releases idle connections of the privately owned transport.
func New(endpoint string, client *http.Client) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("elasticsearch: invalid endpoint")
	}
	owned := client == nil
	if owned {
		client = &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: 90 * time.Second}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &Client{strings.TrimRight(endpoint, "/"), client, owned}, nil
}
func (c *Client) Close() {
	if c.owned {
		c.client.CloseIdleConnections()
	}
}

var name = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,254}$`)
var ErrName = errors.New("elasticsearch: expected one index or alias name")

func (c *Client) request(ctx context.Context, method, path string, body []byte, dst any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.HasSuffix(path, "/_bulk") {
		req.Header.Set("Content-Type", "application/x-ndjson")
	}
	res, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("elasticsearch: HTTP %d", res.StatusCode)
	}
	const maxBody = 16 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxBody {
		return errors.New("elasticsearch: response exceeds 16 MiB")
	}
	return json.Unmarshal(raw, dst)
}

func (c *Client) acknowledged(ctx context.Context, method, path string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	var result struct {
		Acknowledged bool
		Errors       bool
	}
	if err := c.request(ctx, method, path, data, &result); err != nil {
		return err
	}
	if !result.Acknowledged || result.Errors {
		return errors.New("elasticsearch: operation not acknowledged in full")
	}
	return nil
}

func (c *Client) Create(ctx context.Context, index string, mapping json.RawMessage) error {
	if !name.MatchString(index) {
		return ErrName
	}
	return c.acknowledged(ctx, "PUT", "/"+index, map[string]any{"mappings": mapping})
}

// SwapAlias activates the newly populated index. old may be empty on first creation.
func (c *Client) SwapAlias(ctx context.Context, alias, old, next string) error {
	if !name.MatchString(alias) || !name.MatchString(next) || alias == next || old == next || alias == old || old != "" && !name.MatchString(old) {
		return ErrName
	}
	actions := []any{}
	if old != "" {
		actions = append(actions, map[string]any{"remove": map[string]any{"index": old, "alias": alias, "must_exist": true}})
	}
	actions = append(actions, map[string]any{"add": map[string]any{"index": next, "alias": alias, "is_write_index": true}})
	return c.acknowledged(ctx, "POST", "/_aliases", map[string]any{"actions": actions})
}
func (c *Client) Refresh(ctx context.Context, index string) error {
	if !name.MatchString(index) {
		return ErrName
	}
	var result struct {
		Shards *struct{ Failed int } `json:"_shards"`
	}
	if err := c.request(ctx, "POST", "/"+index+"/_refresh", nil, &result); err != nil {
		return err
	}
	if result.Shards == nil || result.Shards.Failed != 0 {
		return errors.New("elasticsearch: incomplete refresh")
	}
	return nil
}

type Document struct {
	ID      string
	Version int64
	Source  json.RawMessage
}
type Result struct {
	ID     string `json:"_id"`
	Status int    `json:"status"`
	Error  *struct {
		Type string `json:"type"`
	} `json:"error"`
}

func (r Result) OK() bool { return r.Status/100 == 2 && r.Error == nil }
func (r Result) Stale() bool {
	return r.Status == 409 && r.Error != nil && r.Error.Type == "version_conflict_engine_exception"
}

var ErrPartial = errors.New("elasticsearch: one or more bulk items failed")

// Bulk returns results in request order even on ErrPartial. Each item carries a
// strictly increasing external version. A transport error leaves outcome unknown.
func (c *Client) Bulk(ctx context.Context, index string, docs []Document) ([]Result, error) {
	if !name.MatchString(index) {
		return nil, ErrName
	}
	if len(docs) == 0 {
		return nil, nil
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	for _, doc := range docs {
		if doc.ID == "" || len(doc.ID) > 512 || !utf8.ValidString(doc.ID) || doc.Version <= 0 || !bytes.HasPrefix(bytes.TrimSpace(doc.Source), []byte("{")) {
			return nil, errors.New("elasticsearch: expected id, positive version and JSON object")
		}
		if err := enc.Encode(map[string]any{"index": map[string]any{"_id": doc.ID, "version": doc.Version, "version_type": "external"}}); err != nil {
			return nil, err
		}
		if err := enc.Encode(doc.Source); err != nil {
			return nil, err
		}
	}
	var result struct {
		Errors *bool
		Items  []struct{ Index Result }
	}
	if err := c.request(ctx, "POST", "/"+index+"/_bulk", body.Bytes(), &result); err != nil {
		return nil, err
	}
	malformed := errors.New("elasticsearch: malformed bulk response")
	if len(result.Items) != len(docs) || result.Errors == nil {
		return nil, malformed
	}
	var err error
	out := make([]Result, len(docs))
	for i, item := range result.Items {
		r := item.Index
		if r.ID != docs[i].ID || r.Status < 200 || r.Status > 599 {
			return nil, malformed
		}
		if !r.OK() {
			err = ErrPartial
		}
		out[i] = r
	}
	if *result.Errors != (err != nil) {
		return nil, malformed
	}
	return out, err
}

type Hit struct {
	ID     string          `json:"_id"`
	Source json.RawMessage `json:"_source"`
}

// Search rejects partial results and returns one page of source documents.
func (c *Client) Search(ctx context.Context, index string, query json.RawMessage, size int) ([]Hit, error) {
	if !name.MatchString(index) {
		return nil, ErrName
	}
	if size < 1 || size > 1000 {
		return nil, errors.New("elasticsearch: expected page size 1..1000")
	}
	body, err := json.Marshal(map[string]any{"query": query, "size": size})
	if err != nil {
		return nil, err
	}
	var res struct {
		TimedOut bool                  `json:"timed_out"`
		Shards   *struct{ Failed int } `json:"_shards"`
		Hits     struct{ Hits []Hit }
	}
	if err := c.request(ctx, "POST", "/"+index+"/_search", body, &res); err != nil {
		return nil, err
	}
	if res.TimedOut || res.Shards == nil || res.Shards.Failed != 0 || res.Hits.Hits == nil {
		return nil, errors.New("elasticsearch: incomplete search")
	}
	return res.Hits.Hits, nil
}
