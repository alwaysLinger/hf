package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"time"
)

// Signer is provided by the selected object SDK. It must return a trusted
// short-lived URL bound to exactly this method and key, without extra headers.
type Signer func(ctx context.Context, method, key string, ttl time.Duration) (string, error)

type Objects struct {
	sign   Signer
	client http.Client
}

func NewObjects(sign Signer, transport http.RoundTripper) (*Objects, error) {
	if sign == nil {
		return nil, errors.New("filesystem: missing signer")
	}
	return &Objects{sign, http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (o *Objects) signed(ctx context.Context, method, key string, ttl time.Duration) (string, error) {
	if err := validate(ctx, key); err != nil {
		return "", err
	}
	if ttl <= 0 {
		return "", fs.ErrInvalid
	}
	raw, err := o.sign(ctx, method, key, ttl)
	if err != nil {
		return "", errors.New("filesystem: URL signing failed")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return "", errors.New("filesystem: invalid signed URL")
	}
	return raw, nil
}

// SignedURL is optional and only authorizes a download.
func (o *Objects) SignedURL(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return o.signed(ctx, "GET", key, ttl)
}

func (o *Objects) request(ctx context.Context, method, key string, body io.Reader) (io.ReadCloser, error) {
	raw, err := o.signed(ctx, method, key, 5*time.Minute)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, body)
	if err != nil {
		return nil, errors.New("filesystem: invalid request")
	}
	res, err := o.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// A url.Error contains the signed URL. Do not include it in application logs.
		return nil, errors.New("filesystem: request failed")
	}
	if res.StatusCode/100 != 2 {
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil, fs.ErrNotExist
		}
		return nil, fmt.Errorf("filesystem: HTTP %d", res.StatusCode)
	}
	return res.Body, nil
}
func (o *Objects) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return o.request(ctx, "GET", key, nil)
}
func (o *Objects) Put(ctx context.Context, key string, src io.Reader) error {
	if src == nil {
		return fs.ErrInvalid
	}
	// Do not transfer ownership of the caller's stream to http.Transport.
	if _, ok := src.(io.Closer); ok {
		src = struct{ io.Reader }{src}
	}
	body, err := o.request(ctx, "PUT", key, src)
	if err != nil {
		return err
	}
	return body.Close()
}
func (o *Objects) Remove(ctx context.Context, key string) error {
	body, err := o.request(ctx, "DELETE", key, nil)
	if err != nil {
		return err
	}
	return body.Close()
}
