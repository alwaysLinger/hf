// Package idcheck implements the default Hyperf 3.2.9 millisecond layout.
package idcheck

import (
	"errors"
	"strconv"
	"sync"
)

const EpochMS int64 = 1560960000000
const maxDelta int64 = 1<<41 - 1
const maxSequence int64 = 1<<12 - 1

var (
	ErrRange     = errors.New("idcheck: out of range")
	ErrBackward  = errors.New("idcheck: clock moved backwards")
	ErrExhausted = errors.New("idcheck: next millisecond required")
)

type Meta struct {
	Epoch  int64 `json:"epoch"`
	MS     int64 `json:"ms"`
	DC     int64 `json:"dc"`
	Worker int64 `json:"worker"`
	Seq    int64 `json:"seq"`
}

func Encode(m Meta) (string, error) {
	if m.Epoch < 0 || m.MS < m.Epoch || m.MS-m.Epoch > maxDelta || m.DC < 0 || m.DC > 31 || m.Worker < 0 || m.Worker > 31 || m.Seq < 0 || m.Seq > maxSequence {
		return "", ErrRange
	}
	id := (m.MS-m.Epoch)<<22 | m.DC<<17 | m.Worker<<12 | m.Seq
	return strconv.FormatInt(id, 10), nil
}
func Decode(wire string, epoch int64) (Meta, error) {
	id, err := strconv.ParseInt(wire, 10, 64)
	interval := id >> 22
	if err != nil || epoch < 0 || id < 0 || strconv.FormatInt(id, 10) != wire || epoch > (1<<63-1)-interval {
		return Meta{}, ErrRange
	}
	return Meta{epoch, epoch + interval, id >> 17 & 31, id >> 12 & 31, id & maxSequence}, nil
}

// Generator tracks one fixed worker and one process. Its initial time is
// captured at construction just like the upstream MetaGenerator.
type Generator struct {
	mu    sync.Mutex
	state Meta
}

func New(epoch, initialMS, dc, worker int64) *Generator {
	return &Generator{state: Meta{Epoch: epoch, MS: initialMS, DC: dc, Worker: worker}}
}

// Next consumes bounded observations of the clock. If the last sequence was
// issued and no later millisecond is supplied, the state remains unchanged.
func (g *Generator) Next(now int64, subsequent ...int64) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m := g.state
	switch {
	case now < m.MS:
		return "", ErrBackward
	case now == m.MS:
		// Upstream takes modulo maxSequence(), i.e. 4095, not 4096.
		m.Seq = (m.Seq + 1) % maxSequence
		if m.Seq == 0 {
			for _, tick := range subsequent {
				if tick > now {
					m.MS = tick
					break
				}
			}
			if m.MS == now {
				return "", ErrExhausted
			}
		}
	default:
		m.Seq = 0
		m.MS = now
	}
	id, err := Encode(m)
	if err == nil {
		g.state = m
	}
	return id, err
}
