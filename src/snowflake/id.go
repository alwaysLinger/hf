// Package snowflake implements the default Hyperf 3.2.9 millisecond layout.
package snowflake

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"
)

const EpochMS int64 = 1560960000000
const maxDelta int64 = 1<<41 - 1
const maxSequence int64 = 1<<12 - 1

var (
	ErrRange    = errors.New("snowflake: out of range")
	ErrBackward = errors.New("snowflake: clock moved backwards")
)

type Meta struct {
	Epoch  int64 `json:"epoch"`
	MS     int64 `json:"ms"`
	DC     int64 `json:"dc"`
	Worker int64 `json:"worker"`
	Seq    int64 `json:"seq"`
}

// Encode returns the canonical decimal representation of a 63-bit ID.
func Encode(m Meta) (string, error) {
	if m.Epoch < 0 || m.MS < m.Epoch || m.MS-m.Epoch > maxDelta || m.DC < 0 || m.DC > 31 || m.Worker < 0 || m.Worker > 31 || m.Seq < 0 || m.Seq > maxSequence {
		return "", ErrRange
	}
	id := (m.MS-m.Epoch)<<22 | m.DC<<17 | m.Worker<<12 | m.Seq
	return strconv.FormatInt(id, 10), nil
}

// Decode validates the wire format and reconstructs the timestamp relative to epoch.
func Decode(wire string, epoch int64) (Meta, error) {
	id, err := strconv.ParseInt(wire, 10, 64)
	interval := id >> 22
	if err != nil || epoch < 0 || id < 0 || strconv.FormatInt(id, 10) != wire || epoch > (1<<63-1)-interval {
		return Meta{}, ErrRange
	}
	return Meta{epoch, epoch + interval, id >> 17 & 31, id >> 12 & 31, id & maxSequence}, nil
}

// Generator serializes one node's sequence. Assign a unique (dc, worker)
// pair per live generator. Reusing a node after restart requires waiting
// past its last issued millisecond. There is no distributed lease.
type Generator struct {
	mu    sync.Mutex
	state Meta
	clock func() int64
}

// New uses Hyperf's default epoch and the system clock.
func New(dc, worker int64) (*Generator, error) {
	return NewWithClock(EpochMS, dc, worker, func() int64 { return time.Now().UnixMilli() })
}

// NewWithClock samples a non-blocking Unix millisecond clock at construction
// and on every attempt. The clock is called serially.
func NewWithClock(epoch, dc, worker int64, clock func() int64) (*Generator, error) {
	if clock == nil {
		return nil, ErrRange
	}
	m := Meta{Epoch: epoch, DC: dc, Worker: worker, MS: clock()}
	if _, err := Encode(m); err != nil {
		return nil, err
	}
	return &Generator{state: m, clock: clock}, nil
}

// Next returns a decimal ID. When a millisecond is full it releases the
// lock and waits for the next tick or ctx cancellation.
func (g *Generator) Next(ctx context.Context) (string, error) {
	for {
		id, err := g.try(ctx)
		if err != nil || id != "" {
			return id, err
		}
		timer := time.NewTimer(time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
		}
	}
}

func (g *Generator) try(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if g.clock == nil {
		return "", ErrRange
	}
	m := g.state
	now := g.clock()
	switch {
	case now < m.MS:
		return "", ErrBackward
	case now == m.MS:
		// Hyperf reserves 4095 for explicitly encoded metadata.
		if m.Seq == maxSequence-1 {
			return "", nil
		}
		m.Seq++
	default:
		m.MS, m.Seq = now, 0
	}
	id, err := Encode(m)
	if err == nil {
		g.state = m
	}
	return id, err
}
