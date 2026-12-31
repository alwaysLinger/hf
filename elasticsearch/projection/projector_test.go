package projection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/database/transaction"
	es "github.com/hyperf/hf/elasticsearch"
	"github.com/hyperf/hf/interop/orderstore"
)

type sink func(context.Context, string, []es.Document) ([]es.Result, error)

func (s sink) Bulk(c context.Context, i string, d []es.Document) ([]es.Result, error) {
	return s(c, i, d)
}
func TestSnapshot(t *testing.T) {
	m := map[string]any{"title": "first"}
	docs, err := prepare([]Change{{"1", 1, m, false}, {"1", 2, m, true}})
	m["title"] = "later"
	if err != nil || string(docs[0].Source) != `{"hf_deleted":false,"title":"first"}` || string(docs[1].Source) != `{"hf_deleted":true}` {
		t.Fatal(docs, err)
	}
	if _, err = prepare([]Change{{"1", 1, map[string]any{"hf_deleted": true}, false}}); err == nil {
		t.Fatal("reserved field accepted")
	}
}

func TestLiveMySQLAfterCommit(t *testing.T) {
	if os.Getenv("M3_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	db, closeDB, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	var writes []es.Document
	failure := errors.New("backend failed")
	p := Projector{sink(func(_ context.Context, _ string, docs []es.Document) ([]es.Result, error) {
		writes = append(writes, docs...)
		if docs[0].Version > 1 {
			return nil, failure
		}
		return []es.Result{{ID: docs[0].ID, Status: 201}}, nil
	}), "orders"}
	ctx := t.Context()
	change := Change{"1", 1, map[string]any{"title": "first"}, false}
	rollback := func(s *transaction.Scope) error {
		if err := p.AfterCommit(s, change); err != nil {
			return err
		}
		return errors.New("abort")
	}
	if r := transaction.Within(ctx, db, rollback); r.State != transaction.RolledBack || len(writes) != 0 {
		t.Fatal(r)
	}
	r := transaction.Within(ctx, db, func(s *transaction.Scope) error {
		if err := s.Nested(ctx, rollback); err == nil {
			return errors.New("missing rollback")
		}
		err := p.AfterCommit(s, change)
		change.Fields["title"] = "later"
		if len(writes) != 0 {
			return errors.New("early publish")
		}
		return err
	})
	if r.State != transaction.Committed || r.Err != nil || len(writes) != 1 || !strings.Contains(string(writes[0].Source), "first") {
		t.Fatal(r, writes)
	}
	change.Version++
	r = transaction.Within(ctx, db, func(s *transaction.Scope) error { return p.AfterCommit(s, change) })
	if r.State != transaction.Committed || !errors.Is(r.Err, failure) || len(writes) != 2 {
		t.Fatal(r)
	}
	t.Log("MySQL root/savepoint rollback writes=0, commit snapshot=first, postcommit failure=committed+error")
}

func TestLiveElasticsearch(t *testing.T) {
	url := os.Getenv("M6_ES_URL")
	if url == "" {
		t.Skip("requires disposable Elasticsearch")
	}
	if url != "http://127.0.0.1:9200" && url != "http://127.0.0.1:19276" {
		t.Fatal("expected a disposable loopback node")
	}
	c, err := es.New(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	alias := fmt.Sprintf("hf-m6-%d", time.Now().UnixNano())
	p := Projector{c, alias}
	old, next, bad := alias+"-a", alias+"-b", alias+"-c"
	defer func() {
		for _, index := range []string{old, next, bad} {
			req, _ := http.NewRequestWithContext(ctx, "DELETE", url+"/"+index, nil)
			res, e := http.DefaultClient.Do(req)
			if e != nil {
				t.Error(e)
				continue
			}
			res.Body.Close()
			if res.StatusCode != 200 && res.StatusCode != 404 {
				t.Error("cleanup", res.StatusCode)
			}
		}
	}()
	mapping := json.RawMessage(`{"dynamic":"strict","properties":{"hf_deleted":{"type":"boolean"},"name":{"type":"keyword"}}}`)
	first := Change{"a", 1, map[string]any{"name": "apple"}, false}
	invalid := Change{"b", 1, map[string]any{"unknown": 1}, false}
	if err = p.Rebuild(ctx, "", old, mapping, nil); err != nil {
		t.Fatal(err)
	}
	// Capture the item statuses before the projector filters successful writes.
	var observed []es.Result
	traced := Projector{Index: alias, Engine: sink(func(ctx context.Context, index string, docs []es.Document) ([]es.Result, error) {
		out, e := c.Bulk(ctx, index, docs)
		observed = out
		return out, e
	})}
	var failed *Failed
	if err = traced.Apply(ctx, first, invalid); !errors.As(err, &failed) || len(failed.Items) != 1 || failed.Items[0].ID != "b" || failed.Items[0].Status != 400 {
		t.Fatal(err)
	}
	if len(observed) != 2 || observed[0].Status != 201 || observed[1].Status != 400 {
		t.Fatal(observed)
	}
	check := func(id string) {
		t.Helper()
		if err := c.Refresh(ctx, alias); err != nil {
			t.Fatal(err)
		}
		hits, err := p.Search(ctx, json.RawMessage(`{"match_all":{}}`), 5)
		if err != nil || id == "" && len(hits) != 0 || id != "" && (len(hits) != 1 || hits[0].ID != id) {
			t.Fatal(hits, err)
		}
	}
	check("a")
	del := Change{ID: "a", Version: 2, Deleted: true}
	if err = p.Apply(ctx, del, first, del); err != nil {
		t.Fatal(err)
	}
	check("")
	if err = p.Rebuild(ctx, old, bad, mapping, []Change{invalid}); !errors.Is(err, es.ErrPartial) {
		t.Fatal(err)
	}
	check("")
	if err = p.Apply(ctx, Change{"a", 3, map[string]any{"name": "restored"}, false}); err != nil {
		t.Fatal(err)
	}
	// A failed rebuild must leave reads and writes on the old index.
	if err = c.Refresh(ctx, old); err != nil {
		t.Fatal(err)
	}
	oldHits, err := c.Search(ctx, old, json.RawMessage(`{"term":{"name":"restored"}}`), 1)
	if err != nil || len(oldHits) != 1 || oldHits[0].ID != "a" {
		t.Fatal("old alias missing", oldHits, err)
	}
	check("a")
	del.Version = 4
	if err = p.Apply(ctx, del); err != nil {
		t.Fatal(err)
	}
	second := Change{"b", 2, map[string]any{"name": "pear"}, false}
	if err = p.Rebuild(ctx, old, next, mapping, []Change{del, second}); err != nil {
		t.Fatal(err)
	}
	if err = p.Apply(ctx, first); err != nil {
		t.Fatal(err)
	}
	check("b")
	if os.Getenv("M3_LIVE") == "1" {
		db, closeDB, err := orderstore.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer closeDB()
		db.SetMaxOpenConns(1)
		if _, err = db.ExecContext(ctx, "CREATE TEMPORARY TABLE hf_scout (id int PRIMARY KEY) ENGINE=InnoDB"); err != nil {
			t.Fatal(err)
		}
		run := func(abort bool) transaction.Outcome {
			return transaction.Within(ctx, db, func(s *transaction.Scope) error {
				if _, err := s.ExecContext(ctx, "INSERT INTO hf_scout VALUES (1)"); err != nil {
					return err
				}
				if err := p.AfterCommit(s, Change{ID: "b", Version: 3, Deleted: true}); err != nil {
					return err
				}
				if abort {
					return errors.New("cancel")
				}
				return nil
			})
		}
		if out := run(true); out.State != transaction.RolledBack {
			t.Fatal(out)
		}
		check("b")
		if out := run(false); out.State != transaction.Committed || out.Err != nil {
			t.Fatal(out)
		}
		check("")
		t.Log("MySQL -> Elasticsearch: rollback visible b, committed delete hidden")
	}
	t.Log("strict mapping bulk=201+400, stale and duplicate after delete ignored, failed rebuild retained old alias, successful cutover preserved tombstone")
}

func TestApplyPartialResult(t *testing.T) {
	var stale es.Result
	if err := json.Unmarshal([]byte(`{"_id":"old","status":409,"error":{"type":"version_conflict_engine_exception"}}`), &stale); err != nil {
		t.Fatal(err)
	}
	results := []es.Result{{ID: "ok", Status: 201}, stale, {ID: "retry", Status: 429}}
	p := Projector{Index: "catalog", Engine: sink(func(_ context.Context, index string, docs []es.Document) ([]es.Result, error) {
		if index != "catalog" || len(docs) != 3 {
			t.Fatalf("unexpected request: %s %v", index, docs)
		}
		return results, es.ErrPartial
	})}
	changes := []Change{{ID: "ok", Version: 1}, {ID: "old", Version: 2, Deleted: true}, {ID: "retry", Version: 3}}
	err := p.Apply(t.Context(), changes...)
	var failed *Failed
	if !errors.Is(err, es.ErrPartial) || !errors.As(err, &failed) || len(failed.Items) != 1 || failed.Items[0] != results[2] {
		t.Fatalf("expected only retry in failures, got %v", err)
	}
	results[0], results[1] = results[1], results[0]
	if err := p.Apply(t.Context(), changes...); err == nil || errors.Is(err, es.ErrPartial) {
		t.Fatalf("out of order results: %v", err)
	}
	results = results[:1]
	if err := p.Apply(t.Context(), changes...); err == nil || errors.Is(err, es.ErrPartial) {
		t.Fatalf("incomplete results: %v", err)
	}
}
