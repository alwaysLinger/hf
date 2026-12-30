package discovery

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"time"
)

type nodeHealth struct {
	failures int
	until    time.Time
	probing  bool
	epoch    uint64
}

// NewResilient enables passive ejection after consecutive failures per URL.
// Like New it defaults to smooth weighted round robin.
func NewResilient(threshold int, cooldown time.Duration) (*Pool, error) {
	if threshold < 1 || cooldown <= 0 {
		return nil, ErrInvalid
	}
	return &Pool{threshold: threshold, cooldown: cooldown, health: make(map[string]*nodeHealth)}, nil
}

// UseWeightedRandom replaces round robin with weighted random selection.
// Choose independent seeds across clients to avoid correlated traffic.
func (p *Pool) UseWeightedRandom(seed uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.random = rand.New(rand.NewPCG(seed, ^seed))
}

// SetPreferDifferentNodeOnRetry makes AcquireForRetry and AcquireWithHistory
// prefer a different URL from the last attempt. It is off by default.
// SetPreferUntriedNodesOnRetry takes precedence while enabled.
func (p *Pool) SetPreferDifferentNodeOnRetry(enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.preferDifferent = enabled
}

// SetPreferUntriedNodesOnRetry makes AcquireWithHistory prefer eligible
// URLs not yet tried in this call. It is off by default. Neither retry
// setting changes Next, Acquire, node health or the number of attempts.
func (p *Pool) SetPreferUntriedNodesOnRetry(enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.preferUntried = enabled
}

// choose runs under p.mu. Only a caller with a feedback path can own a probe.
func (p *Pool) choose(feedback bool, avoid []string) (Node, error) {
	if p.maxSnapshotAge > 0 && len(p.nodes) > 0 && time.Since(p.snapshotAt) >= p.maxSnapshotAge {
		return Node{}, ErrStaleSnapshot
	}
	if feedback && p.health != nil {
		now := time.Now()
		for _, n := range p.nodes {
			if slices.Contains(avoid, n.URL) {
				continue
			}
			h := p.health[n.URL]
			if !h.until.IsZero() && !h.probing && !now.Before(h.until) {
				h.probing = true
				return n, nil
			}
		}
	}
	best := -1
	var total int64
	for i, n := range p.nodes {
		if h := p.health[n.URL]; slices.Contains(avoid, n.URL) || (h != nil && !h.until.IsZero()) {
			continue
		}
		weight := int64(n.Weight)
		total += weight
		if p.random != nil {
			// Weighted reservoir sampling over eligible nodes only.
			if p.random.Int64N(total) < weight {
				best = i
			}
			continue
		}
		p.current[i] += weight
		if best < 0 || p.current[i] > p.current[best] {
			best = i
		}
	}
	if best < 0 {
		return Node{}, ErrNoNodes
	}
	if p.random == nil {
		p.current[best] -= total
	}
	return p.nodes[best], nil
}

// Acquire returns a node and a completion callback. Report nil for success,
// context.Canceled for an abandoned attempt, or a dependency failure.
// Always complete a probe. Duplicate and stale completions are ignored.
func (p *Pool) Acquire() (Node, func(error), error) {
	return p.AcquireWithHistory(nil)
}

// AcquireForRetry works like AcquireWithHistory with only the previous
// attempt's exact URL. Either retry preference can steer the retry to
// another eligible node. Pass an empty URL for the first attempt.
func (p *Pool) AcquireForRetry(previousURL string) (Node, func(error), error) {
	if previousURL == "" {
		return p.Acquire()
	}
	return p.AcquireWithHistory([]string{previousURL})
}

// AcquireWithHistory works like Acquire. Pass this call's previously selected
// URLs in attempt order, oldest first, or nil for the first attempt. The pool
// does not retain or modify the slice. Complete each attempt as for Acquire.
//
// With SetPreferUntriedNodesOnRetry enabled, prefer an eligible or probeable
// URL outside the history. If none remain, prefer any alternative to the last
// URL, as with SetPreferDifferentNodeOnRetry. Both allow normal selection
// when no alternative is eligible. By default the history is ignored.
func (p *Pool) AcquireWithHistory(attemptedURLs []string) (Node, func(error), error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	var last []string
	if len(attemptedURLs) > 0 && (p.preferUntried || p.preferDifferent) {
		last = attemptedURLs[len(attemptedURLs)-1:]
	}
	avoid := last
	if p.preferUntried {
		avoid = attemptedURLs
	}
	n, err := p.choose(true, avoid)
	// An empty candidate set consumes no weight, random draw or probe.
	// Only relax the URL filter, never freshness or health requirements.
	if err == ErrNoNodes && len(avoid) > 1 {
		n, err = p.choose(true, last)
	}
	if err == ErrNoNodes && len(last) != 0 {
		n, err = p.choose(true, nil)
	}
	if err != nil {
		return Node{}, nil, err
	}
	h := p.health[n.URL]
	if h == nil {
		return n, func(error) {}, nil
	}
	epoch := h.epoch
	done := false
	return n, func(err error) {
		ignored := errors.Is(err, context.Canceled)
		p.mu.Lock()
		defer p.mu.Unlock()
		if done || p.health[n.URL] != h || epoch != h.epoch {
			return
		}
		done = true
		probe := h.probing
		h.probing = false
		if ignored {
			return
		}
		if err == nil {
			h.failures = 0
			if probe {
				h.until = time.Time{}
				h.epoch++
				clear(p.current)
			}
			return
		}
		h.failures++
		if probe || h.failures >= p.threshold {
			h.epoch++
			h.until = time.Now().Add(p.cooldown)
			clear(p.current)
		}
	}, nil
}
