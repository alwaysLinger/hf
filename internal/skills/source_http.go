package skills

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode"
)

// Source is configured by the trusted installer. Neither the project nor
// the package may supply a key, choose the server, or receive its token.
// Offline use requires only Key. Client and Now are optional.
type Source struct {
	URL    string
	Key    ed25519.PublicKey
	Client *http.Client
	Token  string
	Now    func() time.Time
}

func (s Source) download(ctx context.Context, asset string, limit int64) ([]byte, error) {
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawPath != "" || u.Opaque != "" || strings.ContainsAny(s.URL, "?#\\") ||
		u.Path != "" && path.Clean(u.Path) != u.Path {
		return nil, errors.New("expected a trusted HTTPS skills index without URL credentials or parameters")
	}
	if asset != "" {
		u = u.ResolveReference(&url.URL{Path: asset})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid HF skills endpoint")
	}
	req.Header.Set("Accept-Encoding", "identity")
	if s.Token != "" {
		if strings.ContainsFunc(s.Token, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
			return nil, errors.New("invalid HF skills access token")
		}
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	// Reuse the TLS transport, never the caller's cookie jar or redirect policy.
	client := http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if s.Client != nil {
		client.Transport = s.Client.Transport
		if s.Client.Timeout > 0 && s.Client.Timeout < client.Timeout {
			client.Timeout = s.Client.Timeout
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HF skills request failed (HTTP %d)", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, errors.New("HF skills response exceeds size limit")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, requestError(ctx, err)
	}
	if int64(len(body)) > limit {
		return nil, errors.New("HF skills response exceeds size limit")
	}
	return body, nil
}

// Network errors and redirects can include credentials or URL query strings.
func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errors.New("HF skills download failed. Check connectivity and the trusted source")
}
