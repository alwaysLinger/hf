package orders

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/hyperf/hf/configcenter"
)

type retryPolicy struct {
	Version  string `json:"version"`
	Attempts int    `json:"attempts"`
}

type policy struct {
	center *configcenter.Center
	active atomic.Pointer[retryPolicy]
}

func newPolicy(source configcenter.Nacos) (*policy, error) {
	p := new(policy)
	center, err := configcenter.NewWithHistory(source, func(_ context.Context, s configcenter.Snapshot) error {
		var next retryPolicy
		if json.Unmarshal(s.Data, &next) != nil ||
			(next != (retryPolicy{"v1", 1}) && next != (retryPolicy{"v2", 2})) {
			return configcenter.ErrInvalid
		}
		p.active.Store(&next)
		return nil
	}, 2)
	if err != nil {
		return nil, err
	}
	p.center = center
	return p, nil
}

// Read once at request admission so retries share the same policy.
func (p *policy) current() (version string, attempts int) {
	active := p.active.Load()
	if active == nil {
		return "", 0
	}
	return active.Version, active.Attempts
}
