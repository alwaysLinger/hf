// A single command per process. source.db and sink.db are never ATTACHed.
package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"

	sqlite3 "github.com/mattn/go-sqlite3"
)

const job = "job-42"
const event = "submit:job-42:v1"

// Faults occur inside a real process. No captured rows are changed afterwards.
var experiment = os.Getenv("HF_SCENARIO")

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func open(name string) *sql.DB {
	db, err := sql.Open("sqlite3", name+".db?_journal_mode=DELETE&_synchronous=FULL&_foreign_keys=on")
	must(err)
	db.SetMaxOpenConns(1)
	must(db.Ping())
	return db
}

type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

func exec(db executor, query string, args ...any) int64 {
	r, err := db.Exec(query, args...)
	must(err)
	n, err := r.RowsAffected()
	must(err)
	return n
}
func schema(src, sink *sql.DB) {
	exec(src, `
        CREATE TABLE jobs(id TEXT PRIMARY KEY NOT NULL);
        CREATE TABLE outbox(
            event_id TEXT PRIMARY KEY NOT NULL,
            job_id TEXT NOT NULL REFERENCES jobs(id),
            kind TEXT NOT NULL CHECK(kind='submit'),
            attempts INTEGER NOT NULL DEFAULT 0,
            acked INTEGER NOT NULL DEFAULT 0 CHECK(acked IN (0,1)),
            UNIQUE(job_id,kind)
        );`)
	exec(sink, `
        CREATE TABLE indexed(job_id TEXT PRIMARY KEY NOT NULL);
        CREATE TABLE deliveries(event_id TEXT NOT NULL);
        CREATE TABLE receipts(event_id TEXT PRIMARY KEY NOT NULL);
        CREATE TABLE effects(event_id TEXT NOT NULL,job_id TEXT NOT NULL);`)
	v, _, _ := sqlite3.Version()
	fmt.Println("sqlite", v)
}

func save(x executor) bool {
	return exec(x, "INSERT INTO jobs(id) VALUES(?) ON CONFLICT(id) DO NOTHING", job) == 1
}
func index(sink *sql.DB, id string, fail bool) bool {
	if fail {
		fmt.Println("index-failed")
		return false
	}
	exec(sink, "INSERT INTO indexed(job_id) VALUES(?) ON CONFLICT DO NOTHING", id)
	return true
}
func notify(sink *sql.DB, eventID, jobID string, fail bool) bool {
	tx, err := sink.Begin()
	must(err)
	defer tx.Rollback()
	exec(tx, "INSERT INTO deliveries(event_id) VALUES(?)", eventID)
	if exec(tx, "INSERT INTO receipts(event_id) VALUES(?) ON CONFLICT DO NOTHING", eventID) == 1 {
		// effects intentionally has no UNIQUE key. The receipt guards this insert.
		if experiment == "wrong-job" {
			jobID = "job-43"
		}
		if experiment != "no-effect" {
			exec(tx, "INSERT INTO effects(event_id,job_id) VALUES(?,?)", eventID, jobID)
		}
		if experiment == "missing-receipt" {
			exec(tx, "DELETE FROM receipts WHERE event_id=?", eventID)
		}
		if experiment == "orphan" {
			exec(tx, "INSERT INTO receipts(event_id) VALUES(?)", "submit:job-99:v1")
		}
		if fail {
			must(tx.Rollback())
			fmt.Println("receiver-rollback")
			return false
		}
		fmt.Println("notify-applied")
	} else {
		if experiment == "twice" {
			exec(tx, "INSERT INTO effects(event_id,job_id) VALUES(?,?)", eventID, jobID)
			fmt.Println("duplicate-applied")
		} else {
			fmt.Println("notify-deduplicated")
		}
	}
	must(tx.Commit())
	return true
}

func submit(src, sink *sql.DB, mode string) {
	tx, err := src.Begin()
	must(err)
	defer tx.Rollback()
	if !save(tx) {
		fmt.Println("duplicate")
		return
	}
	kind := "submit"
	if mode == "reject-outbox" {
		if experiment == "rollback-leak" {
			notify(sink, event, job, false)
		}
		kind = "invalid"
	}
	_, err = tx.Exec("INSERT INTO outbox(event_id,job_id,kind) VALUES(?,?,?)", event, job, kind)
	if mode == "reject-outbox" {
		var e sqlite3.Error
		if !errors.As(err, &e) || e.ExtendedCode != sqlite3.ErrConstraintCheck {
			panic("expected SQLite CHECK failure")
		}
		must(tx.Rollback())
		fmt.Println("outbox-check-failed-rollback")
		return
	}
	must(err)
	if mode == "exit-before-commit" {
		fmt.Println("both-inserted-before-commit")
		os.Exit(71)
	}
	must(tx.Commit())
	if mode == "exit-after-commit" {
		fmt.Println("both-committed")
		os.Exit(72)
	}
	fmt.Println("committed")
}

// Single worker only. The durable attempt counter is diagnostic, not a lease.
func worker(src, sink *sql.DB, mode string) {
	var eid, id string
	err := src.QueryRow("SELECT event_id,job_id FROM outbox WHERE acked=0 ORDER BY event_id LIMIT 1").Scan(&eid, &id)
	if errors.Is(err, sql.ErrNoRows) {
		fmt.Println("empty")
		return
	}
	must(err)
	if experiment != "missed-claim" && exec(src, "UPDATE outbox SET attempts=attempts+1 WHERE event_id=? AND acked=0", eid) != 1 {
		panic("lost pending row")
	}
	if experiment != "no-index" && !index(sink, id, mode == "index-fail") {
		return
	}
	if !notify(sink, eid, id, mode == "receiver-fail") {
		return
	}
	if mode == "exit-before-ack" {
		fmt.Println("receiver-committed-before-ack")
		os.Exit(73)
	}
	if exec(src, "UPDATE outbox SET acked=1 WHERE event_id=? AND acked=0", eid) != 1 {
		panic("lost acknowledgement")
	}
	fmt.Println("acked")
}

func main() {
	if len(os.Args) != 2 {
		panic("one mode required")
	}
	src, sink := open("source"), open("sink")
	defer src.Close()
	defer sink.Close()
	mode := os.Args[1]
	switch mode {
	case "init":
		schema(src, sink)
	case "submit", "reject-outbox", "exit-before-commit", "exit-after-commit":
		submit(src, sink, mode)
	case "index-fail", "receiver-fail", "exit-before-ack", "deliver":
		worker(src, sink, mode)
	default:
		panic("unknown mode")
	}
}
