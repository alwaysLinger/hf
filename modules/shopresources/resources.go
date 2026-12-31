// Package shopresources owns the shop example's shared MySQL and Redis
// registrations. Both business modules borrow the clients from the application.
package shopresources

import (
	"database/sql"

	"github.com/redis/go-redis/v9"

	"github.com/hyperf/hf/interop/orderstore"
)

//hyperf:provide
func Database() (*sql.DB, func() error, error) { return orderstore.Open() }

//hyperf:provide
func Cache() (*redis.Client, func() error, error) { return orderstore.Cache() }
