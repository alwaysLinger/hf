package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type Consul struct{ registry }

var _ Registry = (*Consul)(nil)

func NewConsul(c Config) (*Consul, error) {
	r, e := build(c)
	if e != nil {
		return nil, e
	}
	return &Consul{r}, nil
}

// Register uses a TCP readiness check. Service ID must be unique per instance.
func (c *Consul) Register(ctx context.Context, v Instance) error {
	a, e := parseInstance(v)
	if e != nil {
		return e
	}
	b := marshal(map[string]any{
		"ID": v.ID, "Name": v.Service, "Address": a.Host, "Port": a.Port,
		"Meta":    c.metadata(map[string]string{"Protocol": c.config.Protocol, "Scheme": a.Scheme, "Path": a.Path}),
		"Weights": map[string]int{"Passing": a.Weight, "Warning": 1},
		"Check":   map[string]string{"TCP": net.JoinHostPort(a.Host, strconv.Itoa(a.Port)), "Interval": "1s", "DeregisterCriticalServiceAfter": "2m"},
	})
	_, e = c.request(ctx, "PUT", "/v1/agent/service/register", url.Values{"replace-existing-checks": {"true"}}, b)
	return e
}
func (c *Consul) Deregister(ctx context.Context, v Instance) error {
	if !namePattern.MatchString(v.ID) {
		return ErrInvalid
	}
	_, e := c.request(ctx, "PUT", "/v1/agent/service/deregister/"+v.ID, nil, nil)
	return e
}

// Consult the local agent by ID, including instances with failing checks.
func (c *Consul) owner(ctx context.Context, v Instance) (string, bool, error) {
	raw, err := c.request(ctx, "GET", "/v1/agent/service/"+v.ID, nil, nil)
	if errors.Is(err, ErrMissing) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var entry struct {
		ID   string
		Meta map[string]string
	}
	if json.Unmarshal(raw, &entry) != nil || entry.ID != v.ID {
		return "", false, ErrResponse
	}
	return entry.Meta[groupOwnerKey], true, nil
}

func (c *Consul) Resolve(ctx context.Context, name string) ([]Node, error) {
	if !namePattern.MatchString(name) {
		return nil, ErrInvalid
	}
	raw, e := c.request(ctx, "GET", "/v1/health/service/"+name, url.Values{"passing": {"true"}}, nil)
	if e != nil {
		return nil, e
	}
	return c.decodeHealth(raw)
}

func (c *Consul) decodeHealth(raw []byte) ([]Node, error) {
	var entries []struct {
		Service struct {
			Address string
			Port    int
			Meta    map[string]string
			Weights struct{ Passing int }
		}
		Checks []struct{ Status string }
	}
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return nil, ErrResponse
	}
	var nodes []Node
records:
	for _, r := range entries {
		s := r.Service
		if p := s.Meta["Protocol"]; p != "" && p != c.config.Protocol {
			continue
		}
		for _, check := range r.Checks {
			if check.Status != "passing" {
				continue records
			}
		}
		if s.Weights.Passing < 0 {
			return nil, ErrResponse
		}
		n, e := (address{s.Address, s.Port, s.Meta["Scheme"], s.Meta["Path"], max(1, s.Weights.Passing)}).node()
		if e != nil {
			return nil, e
		}
		nodes = append(nodes, n)
	}
	return ordered(nodes), nil
}

func validKey(key string) bool {
	for _, k := range strings.Split(key, "/") {
		if !namePattern.MatchString(k) {
			return false
		}
	}
	return true
}
func (c *Consul) GetKV(ctx context.Context, key string) ([]byte, error) {
	if !validKey(key) {
		return nil, ErrInvalid
	}
	return c.request(ctx, "GET", "/v1/kv/"+key, url.Values{"raw": {"true"}}, nil)
}
func (c *Consul) PutKV(ctx context.Context, key string, value []byte) error {
	if !validKey(key) {
		return ErrInvalid
	}
	result, e := c.request(ctx, "PUT", "/v1/kv/"+key, nil, value)
	if e != nil {
		return e
	}
	if strings.TrimSpace(string(result)) != "true" {
		return ErrResponse
	}
	return nil
}
