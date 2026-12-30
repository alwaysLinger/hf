package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Endpoint         string       // registry HTTP(S) origin, without an API path
	Protocol         string       // default "jsonrpc-http"
	Group, Namespace string       // Nacos options
	Token            string       // Consul ACL token
	Client           *http.Client // optional shared transport
}

var namePattern = regexp.MustCompile("^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,126}$")
var ErrResponse = errors.New("discovery: invalid registry response")
var ErrMissing = errors.New("discovery: key not found")

type registry struct {
	config Config
	client http.Client
}

func build(c Config) (registry, error) {
	u, e := parseEndpoint(c.Endpoint)
	if e != nil || (u.Path != "" && u.Path != "/") {
		return registry{}, ErrInvalid
	}
	c.Endpoint = strings.TrimSuffix(c.Endpoint, "/")
	if c.Protocol == "" {
		c.Protocol = "jsonrpc-http"
	}
	if !namePattern.MatchString(c.Protocol) {
		return registry{}, ErrInvalid
	}
	if c.Group == "" {
		c.Group = "DEFAULT_GROUP"
	}
	h := http.Client{}
	if c.Client != nil {
		h = *c.Client
	}
	if h.Timeout == 0 {
		h.Timeout = 4 * time.Second
	}
	// Do not forward tokens through redirects or rewrite a registration as a GET.
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return registry{config: c, client: h}, nil
}

func registrationMetadata(ctx context.Context, values map[string]string) map[string]string {
	if marker := RegistrationMarker(ctx); marker != "" {
		values[groupOwnerKey] = marker
	}
	return values
}

func (r *registry) request(ctx context.Context, method, path string, params url.Values, body []byte) ([]byte, error) {
	raw, _, err := r.requestHeaders(ctx, method, path, params, body)
	return raw, err
}

func (r *registry) requestHeaders(ctx context.Context, method, path string, params url.Values, body []byte) ([]byte, http.Header, error) {
	addr := r.config.Endpoint + path
	if len(params) > 0 {
		addr += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, addr, bytes.NewReader(body))
	if err != nil {
		return nil, nil, ErrInvalid
	}
	if r.config.Token != "" {
		req.Header.Set("X-Consul-Token", r.config.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.HasPrefix(path, "/v1/kv/") {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	serviceLookup := method == "GET" && strings.HasPrefix(path, "/v1/agent/service/")
	if serviceLookup && strings.EqualFold(res.Header.Get("X-Consul-Results-Filtered-By-ACLs"), "true") {
		return nil, nil, ErrResponse
	}
	if res.StatusCode == 404 && (strings.HasPrefix(path, "/v1/kv/") || serviceLookup) {
		return nil, nil, ErrMissing
	}
	if res.StatusCode != 200 {
		return nil, nil, fmt.Errorf("%w: HTTP %d", ErrResponse, res.StatusCode)
	}
	const maxSize = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxSize {
		return nil, nil, ErrResponse
	}
	return raw, res.Header, nil
}

type address struct {
	Host         string
	Port         int
	Scheme, Path string
	Weight       int
}

func parseInstance(v Instance) (address, error) {
	u, err := parseEndpoint(v.Node.URL)
	if err != nil || !namePattern.MatchString(v.ID) || !namePattern.MatchString(v.Service) || v.Node.Weight < 0 || v.Node.Weight > 65535 {
		return address{}, ErrInvalid
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		return address{}, ErrInvalid
	}
	return address{u.Hostname(), p, u.Scheme, u.EscapedPath(), max(1, v.Node.Weight)}, nil
}

func (a address) node() (Node, error) {
	if a.Scheme == "" {
		a.Scheme = "http"
	}
	if a.Host == "" || a.Port <= 0 || a.Port > 65535 || a.Weight <= 0 || a.Weight > 1000000 || (a.Path != "" && !strings.HasPrefix(a.Path, "/")) {
		return Node{}, ErrResponse
	}
	endpoint := a.Scheme + "://" + net.JoinHostPort(a.Host, strconv.Itoa(a.Port)) + a.Path
	u, err := parseEndpoint(endpoint)
	if err != nil || u.Hostname() != a.Host || u.Port() != strconv.Itoa(a.Port) {
		return Node{}, ErrResponse
	}
	return Node{endpoint, a.Weight}, nil
}

func ordered(nodes []Node) []Node {
	slices.SortFunc(nodes, func(a, b Node) int { return strings.Compare(a.URL, b.URL) })
	return nodes
}
func marshal(x any) []byte { b, _ := json.Marshal(x); return b }
