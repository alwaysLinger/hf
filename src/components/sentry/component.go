// Package sentry builds optional reporting from the application's Sentry profile.
package sentry

import (
	"errors"

	"github.com/hyperf/hyperf-go/src/sentry"
	"github.com/hyperf/hyperf-go/src/telemetry"
)

// HFConfigTemplate contains public, editable settings only.
const HFConfigTemplate = `{"enabled":false,"capacity":256,"logs":false,"metrics":false,"profile_labels":false}`

//hyperf:config path=sentry
func ConfigProvider() map[string]any {
	return map[string]any{
		"enabled": false, "dsn": "", "environment": "local", "release": "dev",
		"capacity": 256, "logs": false, "metrics": false, "profile_labels": false,
	}
}

//hyperf:options sentry
type Options struct {
	Enabled       bool   `config:"enabled"`
	DSN           string `config:"dsn"`
	Environment   string `config:"environment"`
	Release       string `config:"release"`
	Capacity      int    `config:"capacity"`
	Logs          bool   `config:"logs"`
	Metrics       bool   `config:"metrics"`
	ProfileLabels bool   `config:"profile_labels"`
}

//hyperf:provide
func Open(opts *Options) (*sentry.Integration, func() error, error) {
	if opts.Capacity < 1 || opts.Capacity > 4096 {
		return nil, nil, errors.New("invalid sentry capacity")
	}
	if !opts.Enabled {
		signals := telemetry.NewSignals(nil)
		return &sentry.Integration{Signals: signals, Recorder: telemetry.NewRecorder(signals.Observe)}, nil, nil
	}
	return sentry.NewIntegration(sentry.Options{
		DSN: opts.DSN, Environment: opts.Environment, Release: opts.Release, Capacity: opts.Capacity,
		Logs: opts.Logs, Metrics: opts.Metrics, ProfileLabels: opts.ProfileLabels,
	})
}
