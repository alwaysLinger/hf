// Package session stores request-scoped string fields in Redis. Only an opaque
// random ID travels in the browser cookie. Commit before sending any response.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/huangdijia/hyperf-go/src/web"
	"github.com/redis/go-redis/v9"
)

var (
	ErrConflict = errors.New("session: stale or conflicting session")
	ErrClosed   = errors.New("session: already committed")
	errData     = errors.New("session: malformed or oversized data")
	validName   = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
	validID     = regexp.MustCompile("^[0-9a-f]{40}$")
)

const maxBytes = 64 << 10

type Options struct {
	Namespace    string
	Name         string
	TTL          time.Duration
	InsecureHTTP bool // local HTTP development only
}

// Manager shares a caller-owned Redis client across requests.
type Manager struct {
	client redis.Cmdable
	opt    Options
}

func New(client redis.Cmdable, opt Options) (*Manager, error) {
	if opt.Name == "" {
		opt.Name = "hf_session"
	}
	name := strings.ToLower(opt.Name)
	prefixed := strings.HasPrefix(name, "__host-") || strings.HasPrefix(name, "__secure-") || strings.HasPrefix(name, "__http-")
	if client == nil || !validName.MatchString(opt.Namespace) || !validName.MatchString(opt.Name) ||
		opt.TTL < time.Second || opt.TTL%time.Second != 0 || opt.InsecureHTTP && prefixed {
		return nil, errors.New("session: invalid client, namespace, cookie name or whole-second TTL")
	}
	return &Manager{client, opt}, nil
}

func (m *Manager) key(id string) string { return "hf:session:{" + m.opt.Namespace + "}:" + id }

func newID() string {
	var b [20]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Plain string decoding silently accepts JSON null as an empty string.
// Keep a present empty field distinct from a malformed field in Redis.
type storedFields map[string]string

func (f *storedFields) UnmarshalJSON(raw []byte) error {
	var fields map[string]*string
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return errData
	}
	out := make(storedFields, len(fields))
	for k, v := range fields {
		if v == nil {
			return errData
		}
		out[k] = *v
	}
	*f = out
	return nil
}

// A fresh revision on every save detects concurrent changes even if the
// values change and later return to their original state.
type record struct {
	Revision string       `json:"v"`
	Values   storedFields `json:"values"`
	Flash    storedFields `json:"flash"`
}

// Session belongs to one request and one goroutine. After a successful
// commit discard it. Do not share a Session among concurrent handlers.
type Session struct {
	manager               *Manager
	id, original          string
	values, current, next map[string]string
	closed                bool
}

// Load creates a fresh ID if the cookie is absent, invalid, unknown or expired.
// An unavailable backend or malformed stored record is an error.
func (m *Manager) Load(r *http.Request) (*Session, error) {
	if r == nil {
		return nil, errors.New("session: missing request")
	}
	cookies := r.CookiesNamed(m.opt.Name)
	if len(cookies) > 1 {
		return nil, errors.New("session: ambiguous cookies")
	}
	s := &Session{manager: m, values: map[string]string{}, current: map[string]string{}, next: map[string]string{}}
	if len(cookies) == 1 && validID.MatchString(cookies[0].Value) {
		id := cookies[0].Value
		raw, err := m.client.Get(r.Context(), m.key(id)).Result()
		if err == nil {
			var rec record
			if len(raw) > maxBytes || !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &rec) != nil || rec.Revision == "" || rec.Values == nil || rec.Flash == nil {
				return nil, errData
			}
			s.id, s.original, s.values, s.current = id, raw, rec.Values, rec.Flash
			return s, nil
		}
		if !errors.Is(err, redis.Nil) {
			return nil, err
		}
	}
	s.id = newID()
	return s, nil
}

func (s *Session) ID() string { return s.id }

func (s *Session) Get(key string) (string, bool) {
	if v, ok := s.current[key]; ok {
		return v, true
	}
	v, ok := s.values[key]
	return v, ok
}

func (s *Session) Delete(key string) {
	delete(s.values, key)
	delete(s.current, key)
	delete(s.next, key)
}

func (s *Session) Set(key, value string) {
	s.Delete(key)
	s.values[key] = value
}

// Now is visible only in this request.
func (s *Session) Now(key, value string) {
	s.Delete(key)
	s.current[key] = value
}

// Flash is visible now and during the next request that successfully saves.
func (s *Session) Flash(key, value string) {
	s.Now(key, value)
	s.next[key] = value
}

// A single script checks the exact snapshot, reserves a fresh ID if rotating,
// writes the next revision and only then drops the old key.
const commitScript = `
local old=redis.call('GET',KEYS[1])
if ARGV[1]=='' then
  if old then return 0 end
elseif old~=ARGV[1] then return 0 end
if ARGV[2]=='' then
  redis.call('DEL',KEYS[1])
else
  if KEYS[2]~=KEYS[1] and redis.call('EXISTS',KEYS[2])==1 then return 0 end
  redis.call('SET',KEYS[2],ARGV[2],'PX',ARGV[3])
  if KEYS[2]~=KEYS[1] then redis.call('DEL',KEYS[1]) end
end
return 1`

// Action selects the operation on a buffered framework response.
type Action uint8

const (
	Save Action = iota + 1
	Rotate
	Invalidate
)

// Commit appends the session cookie to a buffered response after the
// server-side update succeeds. Existing Set-Cookie headers are preserved.
func (s *Session) Commit(ctx context.Context, response *web.Response, action Action) error {
	if response == nil {
		return errors.New("session: missing response")
	}
	var id string
	switch action {
	case Save:
		id = s.id
	case Rotate:
		id = newID()
	case Invalidate:
		id = ""
	default:
		return errors.New("session: invalid action")
	}
	h := response.Headers
	if h == nil {
		h = make(http.Header)
	}
	if err := s.store(ctx, h, id); err != nil {
		return err
	}
	response.Headers = h
	return nil
}

func (s *Session) commit(ctx context.Context, w http.ResponseWriter, id string) error {
	if w == nil {
		return errors.New("session: missing response writer")
	}
	return s.store(ctx, w.Header(), id)
}

func (s *Session) store(ctx context.Context, h http.Header, id string) error {
	if s.closed {
		return ErrClosed
	}
	if h == nil {
		return errors.New("session: missing headers")
	}
	m := s.manager
	target := s.id
	payload := ""
	age := -1
	if id != "" {
		target = id
		for _, fields := range []map[string]string{s.values, s.next} {
			for k, v := range fields {
				if !utf8.ValidString(k) || !utf8.ValidString(v) {
					return errData
				}
			}
		}
		b, err := json.Marshal(record{rand.Text(), s.values, s.next})
		if err != nil || len(b) > maxBytes {
			return errData
		}
		payload = string(b)
		age = int(m.opt.TTL / time.Second)
	}
	n, err := m.client.Eval(ctx, commitScript, []string{m.key(s.id), m.key(target)}, s.original, payload, m.opt.TTL.Milliseconds()).Int64()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	s.id, s.closed = id, true
	if id == "" {
		clear(s.values)
		clear(s.current)
		clear(s.next)
	}
	cookie := http.Cookie{Name: m.opt.Name, Value: id, MaxAge: age, Path: "/", HttpOnly: true, Secure: !m.opt.InsecureHTTP, SameSite: http.SameSiteLaxMode}
	h.Add("Set-Cookie", cookie.String())
	return nil
}

// Save refreshes the expiry and advances flash fields.
func (s *Session) Save(ctx context.Context, w http.ResponseWriter) error {
	return s.commit(ctx, w, s.id)
}

// Rotate preserves the fields and revokes the previous ID.
func (s *Session) Rotate(ctx context.Context, w http.ResponseWriter) error {
	return s.commit(ctx, w, newID())
}

// Invalidate deletes the record and expires the browser cookie.
func (s *Session) Invalidate(ctx context.Context, w http.ResponseWriter) error {
	return s.commit(ctx, w, "")
}
