package configcenter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 4 << 20

func baseURL(base string) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrInvalid
	}
	return u, nil
}

// Clients are borrowed. Refuse redirects, cap responses and use a finite
// timeout even if the caller supplies an unbounded client and context.
func request(ctx context.Context, client *http.Client, base, suffix string, q url.Values, body any, limit time.Duration) ([]byte, error) {
	u, err := baseURL(base)
	if err != nil {
		return nil, err
	}
	u.Path = strings.TrimRight(u.Path, "/") + suffix
	u.RawQuery = q.Encode()
	u.RawPath = ""
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var reader io.Reader
	method := http.MethodGet
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return nil, ErrInvalid
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if client == nil {
		client = http.DefaultClient
	}
	clone := *client
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := clone.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrNotFound
	case http.StatusNotModified:
		// Only Apollo's conditional read and notification poll have a cursor.
		if q.Get("releaseKey") == "" && q.Get("notifications") == "" {
			return nil, ErrInvalid
		}
		return nil, errUnchanged
	default:
		return nil, fmt.Errorf("configcenter: HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxResponse {
		return nil, ErrInvalid
	}
	return b, nil
}

// Apollo reads a single namespace. The center sends only the last accepted
// release key, so a rejected candidate is retried even if Apollo supports 304.
// An unconditional Fetch rejects a 304 response with ErrInvalid.
type Apollo struct {
	URL, AppID, Cluster, Namespace, IP string
	Client                             *http.Client
}

func (a Apollo) valid() bool {
	for _, s := range []string{a.AppID, a.Cluster, a.Namespace} {
		if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\") {
			return false
		}
	}
	return true
}
func (a Apollo) Fetch(ctx context.Context) (Snapshot, error) { return a.fetchAfter(ctx, "") }
func (a Apollo) fetchAfter(ctx context.Context, last string) (Snapshot, error) {
	if !a.valid() {
		return Snapshot{}, ErrInvalid
	}
	q := url.Values{}
	if a.IP != "" {
		q.Set("ip", a.IP)
	}
	if last != "" {
		q.Set("releaseKey", last)
	}
	b, err := request(ctx, a.Client, a.URL, "/configs/"+a.AppID+"/"+a.Cluster+"/"+a.Namespace, q, nil, 10*time.Second)
	if err != nil {
		return Snapshot{}, err
	}
	var reply struct {
		ReleaseKey     string
		Configurations map[string]json.RawMessage
	}
	if json.Unmarshal(b, &reply) != nil || reply.ReleaseKey == "" || reply.Configurations == nil {
		return Snapshot{}, ErrInvalid
	}
	data, err := json.Marshal(reply.Configurations)
	return Snapshot{reply.ReleaseKey, data}, err
}

// Wait performs a single long poll. Start with after=-1. Advance the cursor
// only after Refresh has accepted the corresponding configuration.
func (a Apollo) Wait(ctx context.Context, after int64) (int64, error) {
	if !a.valid() || after < -1 {
		return after, ErrInvalid
	}
	type notice struct {
		Namespace string `json:"namespaceName"`
		ID        *int64 `json:"notificationId"`
	}
	n, _ := json.Marshal([]notice{{a.Namespace, &after}})
	q := url.Values{"appId": {a.AppID}, "cluster": {a.Cluster}, "notifications": {string(n)}}
	b, err := request(ctx, a.Client, a.URL, "/notifications/v2", q, nil, 65*time.Second)
	if errors.Is(err, errUnchanged) {
		return after, nil
	}
	if err != nil {
		return after, err
	}
	var updates []notice
	if json.Unmarshal(b, &updates) != nil {
		return after, ErrInvalid
	}
	next := after
	for _, item := range updates {
		if item.Namespace == a.Namespace {
			if item.ID == nil {
				return after, ErrInvalid
			}
			if *item.ID > next {
				next = *item.ID
			}
		}
	}
	return next, nil
}

// Nacos uses the v1 configuration endpoint. URL is the server root without
// /nacos. The raw content can be JSON, text or another application format.
type Nacos struct {
	URL, DataID, Group, Tenant string
	Client                     *http.Client
}

func (n Nacos) Fetch(ctx context.Context) (Snapshot, error) {
	if n.DataID == "" || n.Group == "" {
		return Snapshot{}, ErrInvalid
	}
	q := url.Values{"dataId": {n.DataID}, "group": {n.Group}}
	if n.Tenant != "" {
		q.Set("tenant", n.Tenant)
	}
	b, err := request(ctx, n.Client, n.URL, "/nacos/v1/cs/configs", q, nil, 10*time.Second)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{fmt.Sprintf("%x", sha256.Sum256(b)), b}, nil
}

// ZooKeeper accepts a session-bound reader supplied by the application.
// Return bytes and mzxid from a single getData operation, not two reads.
// Client authentication, session renewal and shutdown belong to the caller.
type ZooKeeper struct {
	Path string
	Get  func(ctx context.Context, path string) (data []byte, mzxid int64, err error)
}

func (z ZooKeeper) Fetch(ctx context.Context) (Snapshot, error) {
	if z.Path == "" {
		z.Path = "/conf"
	}
	if z.Get == nil || !strings.HasPrefix(z.Path, "/") || path.Clean(z.Path) != z.Path {
		return Snapshot{}, ErrInvalid
	}
	b, id, err := z.Get(ctx, z.Path)
	if err != nil {
		return Snapshot{}, err
	}
	if id < 0 || !json.Valid(b) {
		return Snapshot{}, ErrInvalid
	}
	return Snapshot{strconv.FormatInt(id, 10), bytes.Clone(b)}, nil
}
