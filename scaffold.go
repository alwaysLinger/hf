package hf

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
)

// ProjectOptions selects the starter and optional components. The zero value
// preserves the offline orders application. With selects features on minimal
// (also implicit when With is non-empty). cache, queue and schedule include
// examples. Use cache-store, queue-core, queue-redis or schedule-local for
// independent capabilities. schedule-local and schedule are mutually exclusive.
type ProjectOptions struct {
	Version string
	Preset  string
	With    []string
}

type starter struct {
	Module, Version                                   string
	Orders, RPC, ORM, Cache, Queue, Schedule, Metrics bool
	Database, RedisOnly, Sentry, Rabbit               bool
	QueueCore, QueueRedis, ScheduleLocal              bool
}

func selectStarter(name string, opts ProjectOptions) (starter, error) {
	s := starter{Module: name, Version: opts.Version}
	switch opts.Preset {
	case "":
		s.Orders = len(opts.With) == 0
	case "orders":
		if len(opts.With) != 0 {
			return s, fmt.Errorf("--with requires the minimal preset")
		}
		s.Orders = true
	case "minimal":
	case "service":
		if len(opts.With) != 0 {
			return s, fmt.Errorf("--with requires the minimal preset")
		}
		s.RPC, s.ORM, s.Cache, s.Queue, s.Schedule, s.Metrics = true, true, true, true, true, true
	default:
		return s, fmt.Errorf("unknown preset %q", opts.Preset)
	}
	seen := map[string]bool{}
	for _, feature := range opts.With {
		if seen[feature] {
			return s, fmt.Errorf("duplicate component %q", feature)
		}
		seen[feature] = true
		switch feature {
		case "database":
			s.Database = true
		case "redis":
			s.RedisOnly = true
		case "sentry":
			s.Sentry = true
		case "rpc":
			s.RPC = true
		case "orm":
			s.ORM = true
		case "cache":
			s.ORM, s.Cache = true, true
		case "cache-store":
			s.Cache = true
		case "queue-core":
			s.QueueCore = true
		case "queue-redis":
			s.QueueRedis = true
		case "queue":
			s.Queue = true
		case "rabbit":
			s.Rabbit = true
		case "schedule":
			s.Queue, s.Schedule = true, true
		case "schedule-local":
			s.ScheduleLocal = true
		case "metrics":
			s.Metrics = true
		default:
			return s, fmt.Errorf("unknown component %q", feature)
		}
	}
	if s.Schedule && s.ScheduleLocal {
		return s, fmt.Errorf("schedule and schedule-local both define the schedule command")
	}
	return s, nil
}

func (s starter) DB() bool        { return s.Database || s.ORM }
func (s starter) Redis() bool     { return s.RedisOnly || s.Cache || s.Streams() }
func (s starter) Scheduler() bool { return s.Schedule || s.ScheduleLocal }
func (s starter) Streams() bool   { return s.Queue || s.QueueRedis }

// The Streams component already provides the registry.
func (s starter) RegistryOnly() bool { return s.QueueCore && !s.Streams() }

func (s starter) Features() string {
	list := []string{"http"}
	for _, f := range []struct {
		name    string
		enabled bool
	}{
		{"rpc", s.RPC}, {"orm", s.ORM}, {"cache", s.Cache && s.ORM}, {"cache-store", s.Cache && !s.ORM},
		{"queue", s.Queue}, {"queue-core", s.RegistryOnly()}, {"queue-redis", s.QueueRedis && !s.Queue},
		{"schedule", s.Schedule}, {"schedule-local", s.ScheduleLocal}, {"metrics", s.Metrics},
		{"database", s.Database}, {"redis", s.RedisOnly}, {"sentry", s.Sentry}, {"rabbit", s.Rabbit},
	} {
		if f.enabled {
			list = append(list, f.name)
		}
	}
	return strings.Join(list, ",")
}

// Runtime sources and corresponding application wiring use the same switches.
func (s starter) includes(path string) bool {
	switch {
	case strings.HasPrefix(path, "templates/"):
		return s.Orders || path == "templates/main.go.tmpl" || path == "templates/go.mod.tmpl"
	case path == "scaffold/AGENTS.md.tmpl":
		return true
	case strings.HasPrefix(path, "scaffold/"):
		if s.Orders {
			return false
		}
		switch strings.TrimPrefix(path, "scaffold/modules/app/") {
		case "components.go.tmpl":
			return s.DB() || s.Streams() || s.RegistryOnly() || s.Sentry
		case "orm.go.tmpl":
			return s.ORM
		case "redis.go.tmpl":
			return s.Redis()
		case "queue.go.tmpl":
			return s.Streams()
		case "rabbit.go.tmpl":
			return s.Rabbit
		case "schedule.go.tmpl":
			return s.Scheduler()
		case "rpc.go.tmpl":
			return s.RPC
		case "metrics.go.tmpl":
			return s.Metrics || s.Sentry
		}
	case strings.HasPrefix(path, "components/database/"), strings.HasPrefix(path, "queue/outbox/"):
		return s.DB()
	case strings.HasPrefix(path, "components/redis/"), strings.HasPrefix(path, "counter/"):
		return s.Redis()
	case strings.HasPrefix(path, "components/queue/"), strings.HasPrefix(path, "queue/redisstream/"):
		return s.Streams()
	case strings.HasPrefix(path, "components/sentry/"), strings.HasPrefix(path, "sentry/"):
		return s.Sentry
	case strings.HasPrefix(path, "starter/catalog/"):
		return s.ORM
	case strings.HasPrefix(path, "cache/lru/"):
		return true
	case strings.HasPrefix(path, "cache/"):
		return s.Cache
	case strings.HasPrefix(path, "queue/rabbit/"):
		return s.Rabbit
	case strings.HasPrefix(path, "schedule/"):
		return s.Scheduler()
	case path == "starter/tasks/schedule.go":
		return s.Schedule
	case strings.HasPrefix(path, "starter/tasks/"), strings.HasPrefix(path, "queue/redisjob/"):
		return s.Queue
	}
	return true
}

func (s starter) render(path string, data []byte) ([]byte, error) {
	t, err := template.New(path).Delims("[[", "]]").Option("missingkey=error").Parse(string(data))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err = t.Execute(&buf, s); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Keep the embedded runtime reproducible even outside the monorepo.
func (s starter) requirements() string {
	var req string
	if s.DB() {
		req += "\nrequire github.com/go-sql-driver/mysql v1.9.3\n\nrequire filippo.io/edwards25519 v1.1.0 // indirect\n"
	}
	// schedule.Config mentions a Redis client even for jobs without leases.
	if s.Redis() || s.ScheduleLocal {
		req += "\nrequire github.com/redis/go-redis/v9 v9.17.3\n\nrequire (\n\tgithub.com/cespare/xxhash/v2 v2.3.0 // indirect\n\tgithub.com/dgryski/go-rendezvous v0.0.0-20200823014737-9f7001d12a5f // indirect\n)\n"
	}
	if s.Scheduler() {
		req += "\nrequire github.com/robfig/cron/v3 v3.0.1\n"
	}
	if s.Rabbit {
		req += "\nrequire github.com/rabbitmq/amqp091-go v1.10.0\n"
	}
	return req
}
