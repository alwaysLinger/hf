// Command redisprobe exercises pooled sessions and transaction boundaries on
// the M3 standalone Redis instance. Its keyspace is restricted to m3:pool:*.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const lifetime = time.Minute

type fields map[string]any
type report struct {
	Version string            `json:"server"`
	Cases   map[string]fields `json:"cases"`
	Passed  int               `json:"passed"`
	OK      bool              `json:"ok"`
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	r, err := run(ctx)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	output := json.NewEncoder(os.Stdout)
	output.SetIndent("", "  ")
	if e := output.Encode(r); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(2)
	}
	if err != nil {
		os.Exit(1)
	}
}

func client(index int) *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:16379", DB: index, Protocol: 2,
		PoolSize: 1, MaxActiveConns: 1, MaxRetries: -1,
		ContextTimeoutEnabled: true,
	})
}

func run(ctx context.Context) (r report, err error) {
	r.Cases = map[string]fields{}
	fixed0, fixed1 := client(0), client(1)
	defer fixed0.Close()
	defer fixed1.Close()
	info, err := fixed0.Info(ctx, "server").Result()
	if err != nil {
		return r, err
	}
	for line := range strings.Lines(info) {
		if value, ok := strings.CutPrefix(line, "redis_version:"); ok {
			r.Version = strings.TrimSpace(value)
		}
	}
	if r.Version == "" {
		return r, errors.New("missing redis_version")
	}

	var suffix [8]byte
	if _, err = rand.Read(suffix[:]); err != nil {
		return r, err
	}
	prefix := fmt.Sprintf("m3:pool:%x:", suffix)
	dbKey := prefix + "marker"
	touched := []string{dbKey}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		err = errors.Join(err, fixed0.Del(cleanup, touched...).Err(), fixed1.Del(cleanup, dbKey).Err())
		r.OK = err == nil
	}()
	if err = fixed0.Set(ctx, dbKey, "db0", lifetime).Err(); err != nil {
		return r, err
	}
	if err = fixed1.Set(ctx, dbKey, "db1", lifetime).Err(); err != nil {
		return r, err
	}

	record := func(name string, f fields, success bool) error {
		r.Cases[name] = f
		if !success {
			return fmt.Errorf("unexpected Redis result in %s", name)
		}
		r.Passed++
		return nil
	}
	for _, mode := range []string{"unguarded_control", "explicit_restore", "discard_private_pool"} {
		fact, ok, e := selection(ctx, mode, dbKey)
		if e != nil {
			return r, e
		}
		if e = record(mode, fact, ok); e != nil {
			return r, e
		}
	}
	// Verify independent DB selection over more than one lease.
	var a, b string
	for range 3 {
		a, err = fixed0.Get(ctx, dbKey).Result()
		if err != nil {
			return r, err
		}
		b, err = fixed1.Get(ctx, dbKey).Result()
		if err != nil {
			return r, err
		}
		if a != "db0" || b != "db1" {
			return r, errors.New("crossed fixed pools")
		}
	}
	if err = record("fixed_pools", fields{"db0": a, "db1": b, "rounds": 3}, true); err != nil {
		return r, err
	}

	for _, kind := range []string{"pipeline_runtime", "tx_runtime", "tx_queue"} {
		left, right := prefix+kind+":left", prefix+kind+":right"
		touched = append(touched, left, right)
		fact, ok, e := commands(ctx, fixed0, kind, left, right)
		if e != nil {
			return r, e
		}
		if e = record(kind, fact, ok); e != nil {
			return r, e
		}
	}

	key := prefix + "version"
	touched = append(touched, key)
	writer := client(0)
	defer writer.Close()
	if err = fixed0.Set(ctx, key, "initial", lifetime).Err(); err != nil {
		return r, err
	}
	conflict := fixed0.Watch(ctx, func(tx *redis.Tx) error {
		if e := writer.Set(ctx, key, "external", lifetime).Err(); e != nil {
			return e
		}
		_, e := tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.Set(ctx, key, "stale", lifetime)
			return nil
		})
		return e
	}, key)
	final, err := fixed0.Get(ctx, key).Result()
	if err != nil {
		return r, err
	}
	refused := errors.Is(conflict, redis.TxFailedErr)
	err = record("watch_conflict", fields{"tx_refused": refused, "observed": final}, refused && final == "external")
	return r, err
}

func selection(ctx context.Context, mode, key string) (fields, bool, error) {
	local := client(0)
	defer func() { local.Close() }()
	pinned := local.Conn()
	defer func() {
		if pinned != nil {
			pinned.Close()
		}
	}()
	first, err := pinned.ClientID(ctx).Result()
	if err != nil {
		return nil, false, err
	}
	if err = pinned.Select(ctx, 1).Err(); err != nil {
		return nil, false, err
	}
	inside, err := pinned.Get(ctx, key).Result()
	if err != nil {
		return nil, false, err
	}
	if mode == "explicit_restore" {
		if err = pinned.Select(ctx, 0).Err(); err != nil {
			return nil, false, err
		}
	}
	err = pinned.Close()
	pinned = nil
	if err != nil {
		return nil, false, err
	}
	if mode == "discard_private_pool" {
		// Own a disposable, single-connection pool. Do not close a shared client.
		if err = local.Close(); err != nil {
			return nil, false, err
		}
		local = client(0)
	}
	next, err := local.ClientID(ctx).Result()
	if err != nil {
		return nil, false, err
	}
	value, err := local.Get(ctx, key).Result()
	if err != nil {
		return nil, false, err
	}
	want := "db0"
	if mode == "unguarded_control" {
		want = "db1"
	}
	same := first == next
	return fields{"same_connection": same, "inside": inside, "next_borrower_saw": value},
		value == want && inside == "db1" && same == (mode != "discard_private_pool"), nil
}

func commands(ctx context.Context, db *redis.Client, kind, left, right string) (fields, bool, error) {
	p := db.Pipeline()
	if kind != "pipeline_runtime" {
		p = db.TxPipeline()
	}
	p.Set(ctx, left, "A", lifetime)
	if kind == "tx_queue" {
		// GET accepts only one key. This error occurs before EXEC.
		p.Do(ctx, "GET", left, right)
	} else {
		// A valid command, but the key is a string when the command runs.
		p.LPush(ctx, left, "invalid")
	}
	p.Set(ctx, right, "B", lifetime)
	results, execErr := p.Exec(ctx)
	if len(results) != 3 || execErr == nil {
		return nil, false, fmt.Errorf("%s expected three commands and an error", kind)
	}
	values, err := db.MGet(ctx, left, right).Result()
	if err != nil {
		return nil, false, err
	}
	if len(values) != 2 {
		return nil, false, errors.New("unexpected MGET length")
	}
	if kind == "tx_queue" {
		rejected := strings.Contains(execErr.Error(), "wrong number of arguments") || strings.Contains(execErr.Error(), "EXECABORT")
		return fields{"queue_rejected": rejected, "stored": values}, rejected && values[0] == nil && values[1] == nil, nil
	}
	middle := results[1].Err()
	wrongtype := middle != nil && strings.HasPrefix(middle.Error(), "WRONGTYPE") && strings.HasPrefix(execErr.Error(), "WRONGTYPE")
	ok := results[0].Err() == nil && results[2].Err() == nil && wrongtype && values[0] == "A" && values[1] == "B"
	return fields{"wrong_type": wrongtype, "stored": values, "first_ok": results[0].Err() == nil, "last_ok": results[2].Err() == nil}, ok, nil
}
