// Package orderstore records acquisition and release without contacting servers.
// Only the temporary shop's resource providers import this test double.
package orderstore

import (
	"context"
	"database/sql"

	"github.com/redis/go-redis/v9"
)

var (
	Calls   []string
	Cancel  context.CancelFunc
	Failure error
)

func record(name string) func() error {
	Calls = append(Calls, "open "+name)
	return func() error {
		Calls = append(Calls, "close "+name)
		return nil
	}
}

func Open() (*sql.DB, func() error, error) {
	return new(sql.DB), record("db"), nil
}

func Cache() (*redis.Client, func() error, error) {
	release := record("redis")
	if Cancel != nil {
		Cancel()
	}
	return new(redis.Client), release, Failure
}
