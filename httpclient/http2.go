// Package httpclient constructs reusable HTTP transports for framework clients.
package httpclient

import (
	"crypto/tls"
	"errors"
	"net/http"
	"time"
)

type HTTP2Config struct {
	TLS      *tls.Config
	AllowH2C bool          // Also allow unencrypted HTTP/2 with prior knowledge.
	Timeout  time.Duration // Whole request, including reading the body. Defaults to 10s.
}

type strictTransport struct {
	*http.Transport
	h2c bool
}

func (s strictTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// A zero HTTP1 bit by itself does not prevent HTTP/1 over a plain http URL.
	if req.URL.Scheme != "https" && !(s.h2c && req.URL.Scheme == "http") {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errors.New("httpclient: HTTP/2 over TLS required")
	}
	return s.Transport.RoundTrip(req)
}

// NewHTTP2 creates a pooled client with no HTTP/1 fallback. It does not follow
// redirects. Reuse it across calls, close response bodies, and close idle
// connections during application shutdown.
func NewHTTP2(c HTTP2Config) (*http.Client, error) {
	if c.Timeout < 0 {
		return nil, errors.New("httpclient: negative timeout")
	}
	if c.Timeout == 0 {
		c.Timeout = 10 * time.Second
	}
	var p http.Protocols
	p.SetHTTP2(true)
	p.SetUnencryptedHTTP2(c.AllowH2C)
	tr := &http.Transport{Protocols: &p, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second}
	cfg := &tls.Config{}
	if c.TLS != nil {
		cfg = c.TLS.Clone()
	}
	verify := cfg.VerifyConnection
	cfg.NextProtos = []string{"h2"}
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		if state.NegotiatedProtocol != "h2" {
			return errors.New("httpclient: missing h2 negotiation")
		}
		if verify != nil {
			return verify(state)
		}
		return nil
	}
	tr.TLSClientConfig = cfg
	return &http.Client{Transport: strictTransport{Transport: tr, h2c: c.AllowH2C}, Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
