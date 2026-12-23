// The demo listens only on loopback. Set TRACE_FILE to a new path for NDJSON.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/huangdijia/hyperf-go/src/example"
)

func run() error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "19502"
	}
	var observer example.Observer
	if name := os.Getenv("TRACE_FILE"); name != "" {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		enc := json.NewEncoder(f)
		var lock sync.Mutex
		observer = func(t example.Trace) error { lock.Lock(); defer lock.Unlock(); return enc.Encode(t) }
	}
	app, closeApp, err := example.New(observer)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: "127.0.0.1:" + port, Handler: app, ReadHeaderTimeout: 5 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	exited := make(chan error, 1)
	go func() { exited <- server.ListenAndServe() }()
	select {
	case err := <-exited:
		return errors.Join(err, closeApp())
	case <-ctx.Done():
		limit, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		err := server.Shutdown(limit)
		if err != nil {
			return errors.Join(err, server.Close())
		}
		return closeApp()
	}
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
