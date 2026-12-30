// Package discovery manages service membership and request selection.
// A pool belongs to one service and is safe to share between goroutines.
package discovery

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Node struct {
	URL    string
	Weight int // zero selects the default weight of one
}

type selectionError struct{ message string }

func (e *selectionError) Error() string { return e.message }

// No request reached a dependency, even when the circuit allowed a probe.
func (*selectionError) CircuitNeutral() bool { return true }

var ErrNoNodes error = &selectionError{"discovery: no healthy nodes"}

// ErrStaleSnapshot means the last non-empty snapshot reached its age limit.
var ErrStaleSnapshot error = &selectionError{"discovery: stale snapshot"}
var ErrInvalid = errors.New("discovery: invalid configuration")

type Pool struct {
	mu              sync.Mutex
	nodes           []Node
	current         []int64
	random          *rand.Rand
	health          map[string]*nodeHealth
	threshold       int
	cooldown        time.Duration
	issued, applied uint64
	snapshotAt      time.Time
	maxSnapshotAge  time.Duration
	preferDifferent bool
	preferUntried   bool
}

func New() *Pool { return &Pool{} }

// SetMaxSnapshotAge limits how long selections may use a snapshot
// since its last successful commit, even if the list did not change.
// Changing the limit does not renew the snapshot or revoke in-flight calls.
// Zero disables the limit (the default). Negative values are invalid.
func (p *Pool) SetMaxSnapshotAge(age time.Duration) error {
	if age < 0 {
		return ErrInvalid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.maxSnapshotAge = age
	return nil
}

func parseEndpoint(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || strings.HasSuffix(u.Host, ":") {
		return nil, ErrInvalid
	}
	if p := u.Port(); p != "" {
		if port, e := strconv.ParseUint(p, 10, 16); e != nil || port == 0 {
			return nil, ErrInvalid
		}
	}
	return u, nil
}

// Replace commits a full, validated snapshot. An empty result drains the pool.
// Equal snapshots preserve the scheduling cursor across periodic refreshes.
func (p *Pool) Replace(nodes []Node) error {
	return p.apply(nodes, 0)
}

func (p *Pool) apply(nodes []Node, seq uint64) error {
	next := slices.Clone(nodes)
	seen := make(map[string]bool, len(next))
	for i := range next {
		n := &next[i]
		if _, e := parseEndpoint(n.URL); e != nil || n.Weight < 0 || n.Weight > 1000000 || seen[n.URL] {
			return fmt.Errorf("%w: node %d", ErrInvalid, i)
		}
		seen[n.URL] = true
		if n.Weight == 0 {
			n.Weight = 1
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq == 0 {
		p.issued++
		seq = p.issued
	}
	// Request-scoped discovery can finish out of order. An earlier request
	// cannot restore a pool drained by a later successful lookup.
	if seq < p.applied {
		return nil
	}
	p.applied = seq
	p.snapshotAt = time.Now()
	if !slices.Equal(next, p.nodes) {
		p.nodes = next
		p.current = make([]int64, len(next))
		if p.health != nil {
			updated := make(map[string]*nodeHealth, len(next))
			for _, n := range next {
				h := p.health[n.URL]
				if h == nil {
					h = &nodeHealth{}
				}
				updated[n.URL] = h
			}
			p.health = updated
		}
	}
	return nil
}

// Len counts the last accepted snapshot, including stale or ejected nodes.
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.nodes)
}

// Next selects a healthy node without feedback. Use Acquire to probe ejected nodes.
func (p *Pool) Next() (Node, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.choose(false, nil)
}

type Instance struct {
	Service, ID string
	Node        Node
}

type Resolver interface {
	Resolve(context.Context, string) ([]Node, error)
}
type Registry interface {
	Resolver
	Register(context.Context, Instance) error
	Deregister(context.Context, Instance) error
}

func (p *Pool) reserve() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.issued++
	return p.issued
}

// Refresh retains the last snapshot on transport and protocol errors.
// Use a single source of updates for each pool.
func (p *Pool) Refresh(ctx context.Context, r Resolver, service string) error {
	if r == nil {
		return ErrInvalid
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	seq := p.reserve()
	nodes, e := r.Resolve(ctx, service)
	if e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return p.apply(nodes, seq)
}

// Watch polls serially. It returns on the first error so the caller can apply
// its own retry and maximum-staleness policy. No background goroutine survives.
func (p *Pool) Watch(ctx context.Context, r Resolver, service string, interval time.Duration) error {
	if interval <= 0 {
		return ErrInvalid
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if e := p.Refresh(ctx, r, service); e != nil {
			return e
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// Serve owns a registration until cancellation or heartbeat failure. The
// application owns its HTTP listener and must make it ready before this call.
func Serve(ctx context.Context, r Registry, v Instance) (err error) {
	reg, err := RegisterScoped(ctx, r, v)
	if err != nil {
		return err
	}
	<-reg.Done()
	return errors.Join(ctx.Err(), reg.Close())
}
