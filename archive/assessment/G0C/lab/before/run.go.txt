// Package engine owns transport, configuration, storage and worker lifetimes.
package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"example.org/hgc/domain"
	"fmt"
	"github.com/redis/go-redis/v9"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"
)

type Config struct {
	DSN, Redis, NS, Addr string
	Legacy               bool
}

func ConfigEnv() (Config, error) {
	c := Config{os.Getenv("HGC_DSN"), os.Getenv("HGC_REDIS"), os.Getenv("HGC_NS"), os.Getenv("HGC_ADDR"), os.Getenv("HGC_LEGACY") == "1"}
	if c.DSN == "" || !regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$").MatchString(c.NS) {
		return c, errors.New("HGC_DSN and a valid HGC_NS are required")
	}
	if c.Addr == "" {
		c.Addr = "127.0.0.1:18080"
	}
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return c, errors.New("prototype requires a loopback listen address")
	}
	return c, nil
}
func Open(ctx context.Context, c Config) (*Store, error) {
	db, err := sql.Open("mysql", c.DSN)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(4)
	if e := db.PingContext(ctx); e != nil {
		db.Close()
		return nil, e
	}
	s := &Store{DB: db, NS: c.NS}
	if c.Redis != "" {
		s.Cache = redis.NewClient(&redis.Options{Addr: c.Redis, MaxRetries: -1, DialTimeout: 150 * time.Millisecond, ReadTimeout: 150 * time.Millisecond, WriteTimeout: 150 * time.Millisecond, ContextTimeoutEnabled: true})
	}
	return s, nil
}
func (s *Store) Close() {
	if s.Cache != nil {
		s.Cache.Close()
	}
	s.DB.Close()
}
func Main(spec domain.Spec) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, spec, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
func run(ctx context.Context, spec domain.Spec, args []string) error {
	if len(args) < 1 {
		return errors.New("expected migrate, serve, worker, once, dump, apply NAME or import")
	}
	cfg, err := ConfigEnv()
	if err != nil {
		return err
	}
	s, err := Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer s.Close()
	w := Worker{Store: s, Sink: SQLSink{s}, Lease: 2 * time.Second}
	a, err := NewAPI(spec, s, w, cfg.Legacy)
	if err != nil {
		return err
	}
	encode := json.NewEncoder(os.Stdout).Encode
	switch args[0] {
	case "migrate":
		return s.Migrate(ctx)
	case "serve":
		srv := &http.Server{Addr: cfg.Addr, Handler: a.Handler(), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
		quit := make(chan error, 1)
		go func() { quit <- srv.ListenAndServe() }()
		select {
		case e := <-quit:
			return e
		case <-ctx.Done():
			end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(end)
		}
	case "worker":
		for ctx.Err() == nil {
			done, e := w.Once(ctx)
			if e != nil && ctx.Err() == nil {
				log.Printf("retry after lease: %v", e)
			}
			if !done || e != nil {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
		return nil
	case "once":
		done, e := w.Once(ctx)
		if e != nil {
			return e
		}
		return encode(map[string]bool{"handled": done})
	case "dump":
		state, e := s.Dump(ctx)
		if e != nil {
			return e
		}
		return encode(state)
	case "apply":
		if len(args) != 2 {
			return errors.New("apply requires action name")
		}
		var in domain.Input
		if e := decode(os.Stdin, &in); e != nil {
			return e
		}
		l, e := a.apply(ctx, args[1], in)
		if e != nil {
			return e
		}
		return encode(l)
	case "import":
		var rows []Snapshot
		if e := decode(os.Stdin, &rows); e != nil {
			return e
		}
		if e := s.Import(ctx, rows); e != nil {
			return e
		}
		return encode(map[string]int{"verified": len(rows)})
	}
	return fmt.Errorf("unknown command %s", args[0])
}
