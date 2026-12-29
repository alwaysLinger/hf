package fake

import (
	"context"
	"slices"
	"sync"

	"github.com/hyperf/hf/queue"
)

// PublishAttempt records one call and the error returned to its caller.
type PublishAttempt struct {
	Message queue.Message
	Err     error
}

// Publisher records queue publications in memory. It is safe for concurrent
// use. Its zero value accepts every valid message.
type Publisher struct {
	mu       sync.Mutex
	results  []error
	next     int
	attempts []PublishAttempt
}

var _ queue.Publisher = (*Publisher)(nil)

// NewPublisher returns successive results for valid, uncanceled calls, then
// ErrUnexpectedCall. With no results it accepts any number of such calls.
func NewPublisher(results ...error) *Publisher {
	return &Publisher{results: slices.Clone(results)}
}

// Publish records even canceled and invalid attempts without consuming a
// preset result. Messages with repeated IDs are recorded individually.
func (p *Publisher) Publish(ctx context.Context, m queue.Message) error {
	err := ctx.Err()
	if err == nil {
		err = m.Validate()
	}
	m.Payload = slices.Clone(m.Payload)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil && len(p.results) > 0 {
		if p.next == len(p.results) {
			err = ErrUnexpectedCall
		} else {
			err = p.results[p.next]
			p.next++
		}
	}
	p.attempts = append(p.attempts, PublishAttempt{Message: m, Err: err})
	return err
}

// Attempts returns a snapshot of all calls in the order they were recorded.
func (p *Publisher) Attempts() []PublishAttempt {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := slices.Clone(p.attempts)
	for i := range out {
		out[i].Message.Payload = slices.Clone(out[i].Message.Payload)
	}
	return out
}

// Published returns a snapshot of the messages accepted without error.
func (p *Publisher) Published() []queue.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []queue.Message
	for _, a := range p.attempts {
		if a.Err == nil {
			a.Message.Payload = slices.Clone(a.Message.Payload)
			out = append(out, a.Message)
		}
	}
	return out
}
