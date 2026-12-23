package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"example.org/hgc/domain"
	"io"
	"net/http"
	"regexp"
)

var nameOK = regexp.MustCompile("^[a-z][a-z0-9_]{0,31}$")

type API struct {
	Store   *Store
	Worker  Worker
	Actions map[string]domain.Rule
	Legacy  bool
}

func NewAPI(spec domain.Spec, store *Store, worker Worker, legacy bool) (*API, error) {
	required := map[string]bool{"create": true, "get": true, "update": true, "delete": true}
	seen := map[string]bool{}
	for _, s := range spec.CRUD {
		if seen[s] || !required[s] {
			return nil, errors.New("bad CRUD: " + s)
		}
		seen[s] = true
	}
	if len(seen) != 4 {
		return nil, errors.New("incomplete CRUD")
	}
	a := &API{store, worker, map[string]domain.Rule{}, legacy}
	for _, v := range spec.Actions {
		if !nameOK.MatchString(v.Name) || seen[v.Name] || v.Rule == nil {
			return nil, errors.New("bad or duplicate action: " + v.Name)
		}
		seen[v.Name] = true
		a.Actions[v.Name] = v.Rule
	}
	return a, nil
}
func answer(w http.ResponseWriter, status int, value any) {
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func failure(w http.ResponseWriter, e error) {
	status, msg := 500, "write failed"
	switch {
	case errors.Is(e, domain.ErrInvalid):
		status, msg = 400, "invalid"
	case errors.Is(e, domain.ErrConflict):
		status, msg = 409, "conflict"
	case errors.Is(e, domain.ErrMissing):
		status, msg = 404, "not found"
	case errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded):
		status, msg = 504, "timeout"
	}
	answer(w, status, map[string]string{"error": msg})
}
func decode(r io.Reader, target any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		return domain.ErrInvalid
	}
	return nil
}
func (a *API) apply(ctx context.Context, name string, in domain.Input) (domain.Lead, error) {
	rule, ok := a.Actions[name]
	if !ok {
		return domain.Lead{}, domain.ErrInvalid
	}
	return a.Store.Change(ctx, name, in, rule)
}
func (a *API) write(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in domain.Input
		if decode(http.MaxBytesReader(w, r.Body, 1<<16), &in) != nil || in.Tenant != "" || (op != "create" && in.ID != "") {
			failure(w, domain.ErrInvalid)
			return
		}
		in.Tenant = tenantHeader(r)
		if op != "create" {
			in.ID = r.PathValue("id")
		}
		var v domain.Lead
		var e error
		status := 200
		switch op {
		case "create":
			v, _, e = a.Store.Create(r.Context(), in, false, false)
			status = 201
		case "update", "delete":
			v, e = a.Store.Change(r.Context(), op, in, nil)
		default:
			v, e = a.apply(r.Context(), op, in)
		}
		if e != nil {
			failure(w, e)
			return
		}
		answer(w, status, v)
	}
}
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if a.Store.DB.PingContext(r.Context()) != nil {
			answer(w, 503, map[string]bool{"ok": false})
			return
		}
		answer(w, 200, map[string]bool{"ok": true})
	})
	m.HandleFunc("POST /v1/leads", a.write("create"))
	m.HandleFunc("GET /v1/leads/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, cache, e := a.Store.Get(r.Context(), tenantHeader(r), r.PathValue("id"))
		if e != nil {
			failure(w, e)
			return
		}
		w.Header().Set("X-Cache", cache)
		answer(w, 200, v)
	})
	m.HandleFunc("PATCH /v1/leads/{id}", a.write("update"))
	m.HandleFunc("DELETE /v1/leads/{id}", a.write("delete"))
	for name := range a.Actions {
		m.HandleFunc("POST /v1/leads/{id}/"+name, a.write(name))
	}
	if a.Legacy {
		m.HandleFunc("POST /submit", a.submit)
		m.HandleFunc("POST /consume", func(w http.ResponseWriter, r *http.Request) {
			ok, err := a.Worker.Once(r.Context())
			if err != nil {
				answer(w, 500, map[string]string{"error": "consume failed"})
				return
			}
			answer(w, 200, map[string]bool{"handled": ok})
		})
	}
	return m
}

func legacyFailure(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	failure(w, err)
}

// Isolated PHP compatibility fixtures. Keep exact field case and byte-based limits.
func (a *API) submit(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<16))
	if err != nil {
		legacyFailure(w, domain.ErrInvalid)
		return
	}
	if !json.Valid(body) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(400)
		_, _ = io.WriteString(w, "Invalid JSON data in request body: Syntax error")
		return
	}
	var v map[string]json.RawMessage
	var in domain.Input
	var fail bool
	if json.Unmarshal(body, &v) != nil || json.Unmarshal(v["tenant"], &in.Tenant) != nil || json.Unmarshal(v["id"], &in.ID) != nil ||
		(v["fail"] != nil && json.Unmarshal(v["fail"], &fail) != nil) {
		legacyFailure(w, domain.ErrInvalid)
		return
	}
	_, created, err := a.Store.Create(r.Context(), in, true, fail)
	if err != nil {
		legacyFailure(w, err)
		return
	}
	answer(w, 200, map[string]any{"tenant": in.Tenant, "id": in.ID, "created": created})
}

// X-Tenant-B64 is required for every v1 request. Never interpret a whitespace-normalized raw tenant.
func tenantHeader(r *http.Request) string {
	values := r.Header.Values("X-Tenant-B64")
	if len(values) != 1 || len(r.Header.Values("X-Tenant")) != 0 {
		return ""
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(values[0])
	if err != nil || base64.RawURLEncoding.EncodeToString(b) != values[0] {
		return ""
	}
	return string(b)
}
