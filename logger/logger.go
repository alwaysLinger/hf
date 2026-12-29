// Package logger creates application-scoped, named JSON loggers using slog.
package logger

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
)

// Channel configures one sink. Writers stay owned by the caller.
// Redact applies to named attributes, including those inside slog.Group.
// It does not inspect message text or arbitrary Go values.
type Channel struct {
	Writer io.Writer
	Level  slog.Leveler
	Redact []string
}

type key struct{ channel, name string }
type Factory struct {
	mu       sync.Mutex
	output   sync.Mutex
	channels map[string]slog.Handler
	cached   map[key]*slog.Logger
}
type sink struct {
	mu *sync.Mutex
	w  io.Writer
}

func (s sink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// New compiles a fixed set of channels. Channels in one factory may share a writer.
func New(channels map[string]Channel) (*Factory, error) {
	if len(channels) == 0 {
		return nil, errors.New("logger: no channels")
	}
	f := &Factory{channels: make(map[string]slog.Handler), cached: make(map[key]*slog.Logger)}
	for k, c := range channels {
		if strings.TrimSpace(k) == "" || c.Writer == nil {
			return nil, errors.New("logger: channel name and writer required")
		}
		hidden := map[string]bool{}
		for _, field := range c.Redact {
			hidden[strings.ToLower(field)] = true
		}
		opts := &slog.HandlerOptions{Level: c.Level, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if hidden[strings.ToLower(a.Key)] {
				return slog.String(a.Key, "[redacted]")
			}
			for _, name := range groups {
				if hidden[strings.ToLower(name)] {
					return slog.String(a.Key, "[redacted]")
				}
			}
			return a
		}}
		f.channels[k] = slog.NewJSONHandler(sink{&f.output, c.Writer}, opts)
	}
	return f, nil
}

// Get caches by channel and name. Use a finite set of component names, then
// With on the returned logger for request-specific fields.
func (f *Factory) Get(name, channel string) (*slog.Logger, error) {
	h, ok := f.channels[channel]
	if !ok || strings.TrimSpace(name) == "" {
		return nil, errors.New("logger: missing name or unknown channel")
	}
	k := key{channel, name}
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.cached[k]; l != nil {
		return l, nil
	}
	l := slog.New(h).With("channel", channel, "name", name)
	f.cached[k] = l
	return l, nil
}
