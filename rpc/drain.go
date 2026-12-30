package rpc

import "sync"

const serverDraining = -32002

// Each transport owns its admission state. The lock never spans a handler
// or network operation. A non-nil done channel permanently seals admission.
type callDrain struct {
	mu     sync.Mutex
	active int
	done   chan struct{}
}

func (d *callDrain) begin() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done == nil {
		d.done = make(chan struct{})
		if d.active == 0 {
			close(d.done)
		}
	}
	return d.done
}

// A fast refusal before reading an HTTP body is only a preliminary check.
// admit must still arbitrate with begin once the complete body is available.
func (d *callDrain) draining() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.done != nil
}

// Only multiplexed connections need a slot. Reserve it atomically with
// admission so draining still takes precedence over a full connection.
func (d *callDrain) admit(slots chan struct{}) *Error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done != nil {
		return &Error{Code: serverDraining, Message: "Server draining"}
	}
	if slots != nil {
		select {
		case slots <- struct{}{}:
		default:
			return &Error{Code: multiplexBusy, Message: "Server busy"}
		}
	}
	d.active++
	return nil
}

// Multiplex slots are released before writing. All transports keep counting
// the admitted call until the write has finished or been abandoned.
func (d *callDrain) finish() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active--
	if d.done != nil && d.active == 0 {
		close(d.done)
	}
}
