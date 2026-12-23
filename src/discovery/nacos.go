package discovery

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Nacos is the ephemeral-instance HTTP v1 adapter.
type Nacos struct{ registry }

var _ Registry = (*Nacos)(nil)

const prefix = "/nacos/v1/ns/instance"

func NewNacos(c Config) (*Nacos, error) {
	if c.Token != "" {
		return nil, ErrInvalid
	}
	r, e := build(c)
	if e != nil {
		return nil, e
	}
	return &Nacos{r}, nil
}
func (n *Nacos) params(name string) url.Values {
	q := url.Values{"serviceName": {name}, "groupName": {n.config.Group}}
	if n.config.Namespace != "" {
		q.Set("namespaceId", n.config.Namespace)
	}
	return q
}
func (n *Nacos) instance(v Instance) (url.Values, error) {
	a, e := parseInstance(v)
	if e != nil || net.ParseIP(a.Host) == nil || a.Weight > 10000 {
		return nil, ErrInvalid
	}
	q := n.params(v.Service)
	q.Set("ip", a.Host)
	q.Set("port", strconv.Itoa(a.Port))
	q.Set("ephemeral", "true")
	q.Set("weight", strconv.Itoa(a.Weight))
	q.Set("metadata", string(marshal(map[string]string{"id": v.ID, "protocol": n.config.Protocol, "scheme": a.Scheme, "path": a.Path})))
	return q, nil
}
func (n *Nacos) change(ctx context.Context, method string, v Instance) error {
	q, e := n.instance(v)
	if e != nil {
		return e
	}
	raw, e := n.request(ctx, method, prefix, q, nil)
	if e != nil {
		return e
	}
	if strings.TrimSpace(string(raw)) != "ok" {
		return ErrResponse
	}
	return nil
}
func (n *Nacos) Register(ctx context.Context, v Instance) error   { return n.change(ctx, "POST", v) }
func (n *Nacos) Deregister(ctx context.Context, v Instance) error { return n.change(ctx, "DELETE", v) }
func (n *Nacos) Heartbeat(ctx context.Context, v Instance) error {
	q, e := n.instance(v)
	if e != nil {
		return e
	}
	raw, e := n.request(ctx, "PUT", prefix+"/beat", q, nil)
	if e != nil {
		return e
	}
	var beat struct{ Code int }
	if json.Unmarshal(raw, &beat) != nil {
		return ErrResponse
	}
	if beat.Code == 20404 {
		return n.Register(ctx, v)
	}
	if beat.Code != 10200 {
		return ErrResponse
	}
	return nil
}

func (n *Nacos) Resolve(ctx context.Context, name string) ([]Node, error) {
	if !namePattern.MatchString(name) {
		return nil, ErrInvalid
	}
	q := n.params(name)
	q.Set("healthyOnly", "true")
	raw, e := n.request(ctx, "GET", prefix+"/list", q, nil)
	if e != nil {
		return nil, e
	}
	var response struct {
		Hosts []struct {
			IP       string
			Port     int
			Healthy  bool
			Enabled  *bool
			Weight   *float64
			Metadata map[string]string
		}
	}
	if json.Unmarshal(raw, &response) != nil || response.Hosts == nil {
		return nil, ErrResponse
	}
	var nodes []Node
	for _, h := range response.Hosts {
		if !h.Healthy || (h.Enabled != nil && !*h.Enabled) {
			continue
		}
		m := h.Metadata
		if proto := m["protocol"]; proto != "" && proto != n.config.Protocol {
			continue
		}
		weight := 100
		if h.Weight != nil {
			if *h.Weight <= 0 {
				continue
			}
			if *h.Weight > 10000 {
				return nil, ErrResponse
			}
			// Nacos allows fractional weights; retain hundredths in the pool.
			weight = max(1, int(math.Round(100**h.Weight)))
		}
		if net.ParseIP(h.IP) == nil {
			return nil, ErrResponse
		}
		node, e := (address{h.IP, h.Port, m["scheme"], m["path"], weight}).node()
		if e != nil {
			return nil, e
		}
		nodes = append(nodes, node)
	}
	return ordered(nodes), nil
}
