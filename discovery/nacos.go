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
func (n *Nacos) instance(ctx context.Context, v Instance) (url.Values, error) {
	a, e := parseInstance(v)
	if e != nil || net.ParseIP(a.Host) == nil || a.Weight > 10000 {
		return nil, ErrInvalid
	}
	q := n.params(v.Service)
	q.Set("ip", a.Host)
	q.Set("port", strconv.Itoa(a.Port))
	q.Set("ephemeral", "true")
	q.Set("weight", strconv.Itoa(a.Weight))
	q.Set("metadata", string(marshal(registrationMetadata(ctx, map[string]string{"id": v.ID, "protocol": n.config.Protocol, "scheme": a.Scheme, "path": a.Path}))))
	return q, nil
}
func (n *Nacos) change(ctx context.Context, method string, v Instance) error {
	q, e := n.instance(ctx, v)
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
	q, e := n.instance(ctx, v)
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

const (
	nacosCatalog    = "/nacos/v1/ns/catalog/"
	catalogPageSize = 1000
)

// RegistrationOwner checks the catalog because resolution hides disabled
// addresses. Reject partial pages and check for an unknown service first.
// The Nacos v1 instances endpoint returns 500 for an unknown service.
func (n *Nacos) RegistrationOwner(ctx context.Context, v Instance) (string, bool, error) {
	a, err := parseInstance(v)
	ip := net.ParseIP(a.Host)
	if err != nil || ip == nil || a.Weight > 10000 {
		return "", false, ErrInvalid
	}
	q := n.params(v.Service)
	q.Set("pageNo", "1")
	q.Set("pageSize", strconv.Itoa(catalogPageSize))
	q.Set("groupNameParam", n.config.Group)
	q.Set("serviceNameParam", v.Service)
	raw, err := n.request(ctx, "GET", nacosCatalog+"services", q, nil)
	if err != nil {
		return "", false, err
	}
	var services struct {
		Count       *int
		ServiceList []struct{ Name, GroupName string }
	}
	if json.Unmarshal(raw, &services) != nil || services.ServiceList == nil || services.Count == nil || *services.Count != len(services.ServiceList) {
		return "", false, ErrResponse
	}
	for _, service := range services.ServiceList {
		if service.Name == "" || service.GroupName == "" {
			return "", false, ErrResponse
		}
		if service.Name == v.Service && service.GroupName == n.config.Group {
			return n.addressOwner(ctx, v.Service, ip, a.Port)
		}
	}
	// A new service must still fit on one page during rollback.
	if len(services.ServiceList) >= catalogPageSize {
		return "", false, ErrResponse
	}
	return "", false, nil
}

// Nacos keys an instance by service, cluster and address, not metadata.id.
func (n *Nacos) addressOwner(ctx context.Context, service string, ip net.IP, port int) (string, bool, error) {
	q := n.params(service)
	q.Set("pageNo", "1")
	q.Set("pageSize", strconv.Itoa(catalogPageSize))
	q.Set("clusterName", "DEFAULT")
	raw, err := n.request(ctx, "GET", nacosCatalog+"instances", q, nil)
	if err != nil {
		return "", false, err
	}
	var result struct {
		Count *int
		List  []struct {
			IP       string
			Port     int
			Metadata map[string]string
		}
	}
	if json.Unmarshal(raw, &result) != nil || result.List == nil || result.Count == nil || *result.Count != len(result.List) {
		return "", false, ErrResponse
	}
	for _, host := range result.List {
		addr := net.ParseIP(host.IP)
		if addr == nil || host.Port <= 0 || host.Port > 65535 {
			return "", false, ErrResponse
		}
		if ip.Equal(addr) && host.Port == port {
			return host.Metadata[groupOwnerKey], true, nil
		}
	}
	if len(result.List) >= catalogPageSize {
		return "", false, ErrResponse
	}
	return "", false, nil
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
			Healthy  *bool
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
		// A missing health flag (including a null host) must not turn
		// a malformed list into a successful drain of the pool.
		if h.Healthy == nil {
			return nil, ErrResponse
		}
		if !*h.Healthy || (h.Enabled != nil && !*h.Enabled) {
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
