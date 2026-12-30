// Standalone Linux acceptance fixture. All network listeners bind to loopback.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	out       = os.Getenv("REC_OUT")
	consulURL = os.Getenv("M5_DISCOVERY_CONSUL")
	service   = os.Getenv("REC_SERVICE")
)

func fail(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool, msg string, args ...any) {
	if !ok {
		panic(fmt.Sprintf(msg, args...))
	}
}
func listen() net.Listener {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	fail(e)
	return l
}

type journal struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func openLog(name string) *journal {
	f, e := os.OpenFile(filepath.Join(out, name+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	fail(e)
	return &journal{enc: json.NewEncoder(f)}
}
func (j *journal) put(v any) { j.mu.Lock(); defer j.mu.Unlock(); fail(j.enc.Encode(v)) }
func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	fail(json.NewEncoder(w).Encode(v))
}

type sample struct {
	At                              int64
	PID                             int
	Role, Label                     string
	RSSKiB, HWMKiB, Goroutines, TCP int
}

func resources(role, label string) sample {
	s := sample{At: time.Now().UnixNano(), PID: os.Getpid(), Role: role, Label: label, Goroutines: runtime.NumGoroutine()}
	b, e := os.ReadFile("/proc/self/status")
	fail(e)
	for line := range strings.SplitSeq(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			s.RSSKiB, e = strconv.Atoi(strings.Fields(line)[1])
			fail(e)
		}
		if strings.HasPrefix(line, "VmHWM:") {
			s.HWMKiB, e = strconv.Atoi(strings.Fields(line)[1])
			fail(e)
		}
	}
	// Inspect only our own connected IPv4/IPv6 stream descriptors.
	// A close concurrent with sampling simply removes that connection.
	files, e := os.ReadDir("/proc/self/fd")
	fail(e)
	for _, f := range files {
		fd, e := strconv.Atoi(f.Name())
		if e != nil {
			continue
		}
		typ, e := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE)
		if e != nil || typ != syscall.SOCK_STREAM {
			continue
		}
		peer, e := syscall.Getpeername(fd)
		if e != nil {
			continue
		}
		switch peer.(type) {
		case *syscall.SockaddrInet4, *syscall.SockaddrInet6:
			s.TCP++
		}
	}
	require(s.RSSKiB > 0 && s.HWMKiB > 0, "missing RSS data")
	return s
}
func serve(role string, mux *http.ServeMux, l net.Listener, cleanup func(context.Context) error) {
	log := openLog(role + "-resources")
	capture := func(label string) { log.put(resources(role, label)) }
	mux.HandleFunc("/_sample", func(w http.ResponseWriter, r *http.Request) { capture(r.URL.Query().Get("label")); w.WriteHeader(204) })
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				capture("tick")
			}
		}
	}()
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(l) }()
	fmt.Printf("http://%s\n", l.Addr())
	select {
	case err := <-done:
		panic(err)
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	fail(server.Shutdown(shutdown))
	fail(cleanup(shutdown))
}
func readBody(r io.Reader) []byte { b, e := io.ReadAll(io.LimitReader(r, 1<<20)); fail(e); return b }
func main() {
	require(runtime.GOOS == "linux" && runtime.GOARCH == "amd64" && runtime.GOMAXPROCS(0) == 1, "requires linux/amd64 and GOMAXPROCS=1")
	host, _, err := net.SplitHostPort(strings.TrimPrefix(consulURL, "http://"))
	require(os.Args[1] == "contract" || err == nil && host == "127.0.0.1", "isolated Consul required")
	switch os.Args[1] {
	case "peer":
		backend()
	case "front":
		frontend()
	case "driver":
		exercise(os.Args[2])
	case "contract":
		contract()
	default:
		fail(errors.New("unknown role"))
	}
}
