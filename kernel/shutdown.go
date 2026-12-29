package kernel

import (
	"context"
	"errors"
	"sync"
)

// A session belongs to one startup, RunContext or command. HTTP requests
// count as active users but keep their own graceful cancellation protocol.
type session struct {
	cancel context.CancelFunc
}

type sessionKind uint8

const (
	startupSession sessionKind = iota
	runSession
	commandSession
)

type shutdown struct {
	mu       sync.Mutex
	active   sync.WaitGroup
	owner    *session
	starting bool
	sessions map[*session]struct{}
	done     chan struct{}
	err      error
}

// Register before touching application dependencies. Only startup and
// RunContext can own the application. The mutex orders Add before Wait.
func (s *shutdown) enter(ctx context.Context, kind sessionKind) (context.Context, *session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done != nil {
		return nil, nil, errors.New("kernel: application closed")
	}
	if s.starting || kind != commandSession && s.owner != nil {
		return nil, nil, errors.New("kernel: application already starting or running")
	}
	child, cancel := context.WithCancel(ctx)
	use := &session{cancel: cancel}
	if s.sessions == nil {
		s.sessions = make(map[*session]struct{})
	}
	s.sessions[use] = struct{}{}
	if kind != commandSession {
		s.starting = kind == startupSession
		s.owner = use
	}
	s.active.Add(1)
	return child, use, nil
}

func (s *shutdown) leave(use *session) (closing bool) {
	s.mu.Lock()
	delete(s.sessions, use)
	if s.owner == use {
		s.owner = nil
		s.starting = false
	}
	closing = s.done != nil
	s.mu.Unlock()
	use.cancel()
	s.active.Done()
	return closing
}

// Command lookup must not race with a partially populated startup map.
// The bound command acquires its own session even if called directly.
func (s *shutdown) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.starting && s.done == nil
}

func (s *shutdown) admitHTTP() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done != nil || s.starting {
		return false
	}
	s.active.Add(1)
	return true
}

// RequestShutdown irreversibly stops admissions and signals startup, the
// serving owner and commands. It does not wait for hooks or active users.
// A handler or hook can call this method without waiting for itself.
func (a *App) RequestShutdown() {
	s := &a.shutdown
	s.mu.Lock()
	if s.done != nil {
		s.mu.Unlock()
		return
	}
	a.BeginDrain()
	s.done = make(chan struct{})
	pending := make([]*session, 0, len(s.sessions))
	for use := range s.sessions {
		pending = append(pending, use)
	}
	s.mu.Unlock()

	for _, use := range pending {
		use.cancel()
	}
	go a.finishShutdown()
}

func (a *App) finishShutdown() {
	s := &a.shutdown
	defer close(s.done)
	s.active.Wait()
	if a.Lifecycle != nil {
		ctx, cancel := context.WithTimeout(context.Background(), a.runtime.ShutdownGrace)
		s.err = a.Lifecycle.stop(ctx)
		cancel()
	}
	if a.Container != nil {
		s.err = errors.Join(s.err, a.Container.Close())
	}
}

// Shutdown initiates shutdown and bounds only this caller's wait. A timeout
// never permits early release of resources still owned by active users.
// Use Close to retrieve the final shared cleanup result after a timeout.
func (a *App) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("kernel: missing shutdown context")
	}
	a.RequestShutdown()
	s := &a.shutdown
	select {
	case <-s.done:
		return s.err
	case <-ctx.Done():
		select {
		case <-s.done:
			return s.err
		default:
			return ctx.Err()
		}
	}
}

// Close waits for active work, then for reverse-order hook and DI cleanup.
// Synchronous callbacks must use RequestShutdown to avoid waiting on themselves.
func (a *App) Close() error {
	return a.Shutdown(context.Background())
}
