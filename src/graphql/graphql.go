// Package graphql binds a graphql-go schema to a buffered framework route.
package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"

	gql "github.com/graphql-go/graphql"
	"github.com/huangdijia/hyperf-go/src/web"
)

type Request struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
	Operation string         `json:"operationName"`
}

// Endpoint executes a single JSON operation. Prepare is called per request,
// so loaders never share data between users. Authorize in route middleware.
type Endpoint struct {
	Schema   gql.Schema
	MaxBytes int64
	Prepare  func(context.Context) context.Context
}

func (e Endpoint) Handle(r *http.Request) (web.Response, error) {
	if r.Method != http.MethodPost {
		out := web.Text(405, "POST required")
		out.Headers.Set("Allow", "POST")
		return out, nil
	}
	if typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || typ != "application/json" {
		return web.Text(415, "expected application/json"), nil
	}
	if e.MaxBytes <= 0 || e.Schema.QueryType() == nil {
		return web.Response{}, errors.New("graphql: missing limit or query type")
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, e.MaxBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return web.Text(413, "request too large"), nil
		}
		return web.Text(400, "unreadable request"), nil
	}
	var in Request
	if json.Unmarshal(body, &in) != nil || strings.TrimSpace(in.Query) == "" {
		return web.Text(400, "invalid graphql request"), nil
	}
	ctx := r.Context()
	if e.Prepare != nil {
		ctx = e.Prepare(ctx)
	}
	if err := ctx.Err(); err != nil {
		return web.Response{}, err
	}
	result := gql.Do(gql.Params{Schema: e.Schema, RequestString: in.Query, OperationName: in.Operation, VariableValues: in.Variables, Context: ctx})
	data, err := json.Marshal(result)
	return web.Response{Status: 200, Headers: http.Header{"Content-Type": {"application/json"}}, Body: data}, err
}

// Loader batches sibling fields at graphql-go's deferred resolution boundary.
// Create one per request. An omitted key resolves to null. Values and errors
// are memoized only until this operation finishes.
type Loader[K comparable, V any] struct {
	mu       sync.Mutex
	ctx      context.Context
	fetch    func(context.Context, []K) (map[K]V, error)
	pending  []K
	seen     map[K]bool
	results  map[K]V
	failures map[K]error
	limit    int
}

func NewLoader[K comparable, V any](ctx context.Context, limit int, fetch func(context.Context, []K) (map[K]V, error)) *Loader[K, V] {
	return &Loader[K, V]{ctx: ctx, fetch: fetch, limit: limit, seen: map[K]bool{}, results: map[K]V{}, failures: map[K]error{}}
}

// Load returns a deferred resolver, to be returned directly by a field resolver.
func (l *Loader[K, V]) Load(key K) func() (any, error) {
	l.mu.Lock()
	if !l.seen[key] {
		if len(l.seen) >= l.limit {
			l.mu.Unlock()
			return func() (any, error) { return nil, errors.New("graphql: key limit exceeded") }
		}
		l.seen[key] = true
		l.pending = append(l.pending, key)
	}
	l.mu.Unlock()
	return func() (any, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if err := l.ctx.Err(); err != nil {
			return nil, err
		}
		if len(l.pending) > 0 {
			keys := l.pending
			l.pending = nil
			rows, err := l.fetch(l.ctx, keys)
			for _, k := range keys {
				if err != nil {
					l.failures[k] = err
				} else if row, ok := rows[k]; ok {
					l.results[k] = row
				}
			}
		}
		if v, ok := l.results[key]; ok {
			return v, nil
		}
		return nil, l.failures[key]
	}
}
