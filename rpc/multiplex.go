package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hyperf/hf/invocation"
	"github.com/hyperf/hf/protocol"
)

// MultiplexRequest keeps Hyperf's positional or named arguments and metadata
// as JSON. ID is a string, integer or null and is independent of the channel.
type MultiplexRequest struct {
	ID      json.RawMessage
	Path    string
	Data    json.RawMessage
	Extra   json.RawMessage
	Context json.RawMessage
}

// MultiplexResult encodes nil Value as a successful null. Context defaults to
// an empty PHP array. Only return request context that is safe to propagate.
type MultiplexResult struct {
	Value   any
	Context json.RawMessage
}

// MultiplexHandler must honor cancellation. Return *Error to expose a public
// code, message and optional JSON object or array as data.
type MultiplexHandler func(context.Context, MultiplexRequest) (MultiplexResult, error)

// MultiplexServer serves the JSON profile of Hyperf multiplex.default.
type MultiplexServer struct {
	mu      sync.RWMutex
	routes  map[string]MultiplexHandler
	timeout time.Duration
}

// NewMultiplexServer sets the deadline for each handler.
func NewMultiplexServer(timeout time.Duration) (*MultiplexServer, error) {
	if timeout <= 0 {
		return nil, errors.New("rpc: positive timeout required")
	}
	return &MultiplexServer{routes: make(map[string]MultiplexHandler), timeout: timeout}, nil
}

// Handle registers an exact path. Handlers may run concurrently.
func (s *MultiplexServer) Handle(path string, h MultiplexHandler) error {
	if path == "" || h == nil {
		return errors.New("rpc: path and handler required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.routes[path] != nil {
		return errors.New("rpc: duplicate path")
	}
	s.routes[path] = h
	return nil
}

// ServeTCP owns ln and at most maxConns connections. Each permits maxInFlight
// handlers. Excess calls fail with -32000 so heartbeats still work.
// idle bounds each frame read and write. Disconnects cancel active calls.
// On shutdown ServeTCP waits for all handlers to return.
func (s *MultiplexServer) ServeTCP(ctx context.Context, ln net.Listener, maxConns, maxInFlight int, idle time.Duration) error {
	if maxInFlight < 1 {
		return errors.New("rpc: positive in-flight limit required")
	}
	return serveTCP(ctx, ln, maxConns, idle, func(parent context.Context, conn net.Conn) {
		s.serveConn(parent, conn, maxInFlight, idle)
	})
}

func (s *MultiplexServer) serveConn(parent context.Context, conn net.Conn, limit int, idle time.Duration) {
	ctx, cancel := context.WithCancel(parent)
	var calls sync.WaitGroup
	defer func() {
		cancel()
		conn.Close()
		calls.Wait()
	}()
	slots := make(chan struct{}, limit)
	var writing sync.Mutex
	write := func(channel uint32, data []byte, releaseSlot bool) {
		writing.Lock()
		defer writing.Unlock()
		// Release capacity before the peer can see the response. Holding the
		// write lock first keeps queued responses bounded by the same limit.
		if releaseSlot {
			<-slots
		}
		if ctx.Err() != nil {
			return
		}
		if conn.SetWriteDeadline(time.Now().Add(idle)) != nil || protocol.WritePacket(conn, channel, data) != nil {
			// A partial frame makes the stream unusable. Wake the reader too.
			cancel()
			conn.Close()
		}
	}
	for ctx.Err() == nil {
		if conn.SetReadDeadline(time.Now().Add(idle)) != nil {
			return
		}
		channel, body, err := protocol.ReadPacket(conn)
		if err != nil || ctx.Err() != nil {
			return
		}
		if channel == 0 {
			if string(body) != "ping" {
				return
			}
			write(0, []byte("pong"), false)
			continue
		}
		req, failure := decodeMultiplex(body)
		if failure != nil {
			write(channel, multiplexReply{ID: req.ID, Failure: failure}.encode(), false)
			continue
		}
		select {
		case slots <- struct{}{}:
			calls.Go(func() {
				write(channel, s.respondMultiplex(ctx, req), true)
			})
		default:
			busy := &Error{Code: -32000, Message: "Server busy"}
			write(channel, multiplexReply{ID: req.ID, Failure: busy}.encode(), false)
		}
	}
}

// Hyperf decodes both JSON lists and objects into PHP arrays.
func phpArray(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && (b[0] == '[' || b[0] == '{')
}

func decodeMultiplex(body []byte) (req MultiplexRequest, failure *Error) {
	obj, err := Object(body)
	if err != nil || (!validID(obj["id"]) && string(obj["id"]) != "null") || !phpDecodable(obj["id"]) {
		if len(body) <= MaxBytes && (!utf8.Valid(body) || !json.Valid(body)) {
			return req, &Error{Code: ParseError, Message: "Parse error"}
		}
		return req, &Error{Code: InvalidRequest, Message: "Invalid request"}
	}
	req.ID = obj["id"]
	if json.Unmarshal(obj["path"], &req.Path) != nil || req.Path == "" {
		return req, &Error{Code: InvalidRequest, Message: "Invalid request"}
	}
	req.Data, req.Extra, req.Context = obj["data"], obj["extra"], obj["context"]
	if !phpArray(req.Data) ||
		req.Extra != nil && string(req.Extra) != "null" && !phpArray(req.Extra) ||
		req.Context != nil && !phpArray(req.Context) {
		return req, &Error{Code: InvalidParams, Message: "Invalid params"}
	}
	return req, nil
}

func (s *MultiplexServer) respondMultiplex(parent context.Context, req MultiplexRequest) []byte {
	s.mu.RLock()
	h := s.routes[req.Path]
	s.mu.RUnlock()
	if h == nil {
		return multiplexReply{ID: req.ID, Failure: &Error{Code: MethodNotFound, Message: "Method not found"}}.encode()
	}
	ctx, cancel := context.WithTimeout(parent, s.timeout)
	defer cancel()
	reply := multiplexReply{ID: bytes.Clone(req.ID)}
	body, err := invocation.Run(ctx, invocation.RPC, req.Path, func(ctx context.Context) ([]byte, error) {
		reply.Result, reply.Failure = invoke(ctx, func() (any, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			out, err := h(ctx, req)
			reply.Context = out.Context
			return out.Value, err
		})
		return reply.encode(), nil
	})
	if err != nil {
		return multiplexReply{ID: reply.ID, Failure: &Error{Code: InternalError, Message: "Internal error"}}.encode()
	}
	return body
}

type multiplexReply struct {
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Failure *Error          `json:"error,omitempty"`
	Context json.RawMessage `json:"context"`
}

func (r multiplexReply) encode() []byte {
	if r.Failure != nil {
		// Do not mutate handler-owned errors, which may be shared across calls.
		failure := *r.Failure
		if len(failure.Data) == 0 {
			failure.Data = json.RawMessage("[]")
		}
		r.Failure = &failure
		r.Context = nil
	}
	if len(r.Context) == 0 {
		r.Context = json.RawMessage("[]")
	}
	if phpArray(r.Context) && (r.Failure == nil || phpArray(r.Failure.Data)) {
		if b, err := json.Marshal(r); err == nil && len(b) <= MaxBytes && phpDecodable(b) {
			return b
		}
	}
	b, _ := json.Marshal(multiplexReply{
		ID: r.ID, Failure: &Error{Code: InternalError, Message: "Invalid response", Data: json.RawMessage("[]")},
		Context: json.RawMessage("[]"),
	})
	return b
}

// phpDecodable checks already valid Go JSON. Hyperf uses json_decode with
// depth 512 and rejects unpaired UTF-16 escapes preserved by RawMessage.
func phpDecodable(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	depth, quoted := 0, false
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '"':
			quoted = !quoted
		case '\\':
			i++
			if b[i] != 'u' {
				continue
			}
			unit, _ := strconv.ParseUint(string(b[i+1:i+5]), 16, 16)
			i += 4
			if unit < 0xd800 || unit > 0xdfff {
				continue
			}
			if unit >= 0xdc00 || !bytes.HasPrefix(b[i+1:], []byte("\\u")) {
				return false
			}
			low, _ := strconv.ParseUint(string(b[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		case '[', '{':
			if !quoted {
				depth++
				if depth >= 512 {
					return false
				}
			}
		case ']', '}':
			if !quoted {
				depth--
			}
		}
	}
	return true
}
