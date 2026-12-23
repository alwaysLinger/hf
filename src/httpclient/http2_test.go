package httpclient_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/httpclient"
)

func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestHTTP2Multiplex(t *testing.T) {
	started := make(chan string, 1)
	abandoned := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.TLS == nil || r.TLS.NegotiatedProtocol != "h2" {
			t.Error("expected HTTP/2 over TLS")
			return
		}
		if r.URL.Path == "/slow" {
			started <- r.RemoteAddr
			<-r.Context().Done()
			close(abandoned)
			return
		}
		w.Header().Set("Trailer", "X-Finish")
		io.WriteString(w, r.RemoteAddr)
		w.Header().Set("X-Finish", "ok")
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	c, err := httpclient.NewHTTP2(httpclient.HTTP2Config{TLS: &tls.Config{RootCAs: roots}, Timeout: 4 * time.Second})
	require(t, err)
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	slow, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/slow", nil)
	require(t, err)
	result := make(chan error, 1)
	go func() {
		resp, e := c.Do(slow)
		if resp != nil {
			resp.Body.Close()
		}
		result <- e
	}()
	var conn string
	select {
	case conn = <-started:
	case e := <-result:
		t.Fatalf("slow stream exited: %v", e)
	case <-time.After(5 * time.Second):
		t.Fatal("start timeout")
	}
	check := func() {
		t.Helper()
		res, err := c.Get(server.URL + "/fast")
		require(t, err)
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		require(t, err)
		if res.ProtoMajor != 2 || string(b) != conn || res.Trailer.Get("X-Finish") != "ok" {
			t.Fatalf("connection or trailer mismatch: %s %v", res.Proto, res.Trailer)
		}
	}
	check()
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-abandoned:
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation not observed")
	}
	check()
	t.Log("TLS ALPN h2: 3 streams on one connection; cancel slow stream, preserve sibling, read trailers and reuse connection")
}

func TestHTTP2Only(t *testing.T) {
	if _, e := httpclient.NewHTTP2(httpclient.HTTP2Config{Timeout: -1}); e == nil {
		t.Fatal("negative timeout")
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer plain.Close()
	c, err := httpclient.NewHTTP2(httpclient.HTTP2Config{})
	require(t, err)
	defer c.CloseIdleConnections()
	if resp, err := c.Get(plain.URL); err == nil {
		resp.Body.Close()
		t.Fatal("HTTP/1 fallback")
	}
	onlyH1 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("fallback request reached H1 server") }))
	onlyH1.Config.ErrorLog = log.New(io.Discard, "", 0)
	onlyH1.StartTLS()
	defer onlyH1.Close()
	trust := x509.NewCertPool()
	trust.AddCert(onlyH1.Certificate())
	tlsClient, err := httpclient.NewHTTP2(httpclient.HTTP2Config{TLS: &tls.Config{RootCAs: trust}})
	require(t, err)
	defer tlsClient.CloseIdleConnections()
	if resp, err := tlsClient.Get(onlyH1.URL); err == nil {
		resp.Body.Close()
		t.Fatal("H1 TLS fallback")
	}
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	h2c := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Error("expected h2c")
		}
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	}))
	h2c.Config.Protocols = &p
	h2c.Start()
	defer h2c.Close()
	other, err := httpclient.NewHTTP2(httpclient.HTTP2Config{AllowH2C: true})
	require(t, err)
	defer other.CloseIdleConnections()
	res, err := other.Get(h2c.URL)
	require(t, err)
	defer res.Body.Close()
	if res.ProtoMajor != 2 || res.StatusCode != http.StatusTemporaryRedirect {
		t.Fatal("h2c or redirect policy")
	}
}
