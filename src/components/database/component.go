// Package database registers a single application-owned MySQL pool.
package database

import (
	"database/sql"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hyperf-go/src/database"
)

// HFConfigTemplate contains public, editable settings only.
const HFConfigTemplate = `{"max_open":16,"max_idle":4,"lifetime":"3m","idle_timeout":"0s"}`

//hyperf:config path=database
func ConfigProvider() map[string]any {
	return map[string]any{
		"dsn": "hf@tcp(127.0.0.1:3306)/hf", "max_open": 16, "max_idle": 4,
		"lifetime": "3m", "idle_timeout": "0s",
	}
}

//hyperf:options database
type Options struct {
	DSN         string        `config:"dsn"`
	MaxOpen     int           `config:"max_open"`
	MaxIdle     int           `config:"max_idle"`
	Lifetime    time.Duration `config:"lifetime"`
	IdleTimeout time.Duration `config:"idle_timeout"`
}

//hyperf:provide
func Open(opts *Options) (*sql.DB, func() error, error) {
	cfg, err := mysql.ParseDSN(opts.DSN)
	if err != nil || cfg.DBName == "" {
		return nil, nil, errors.New("invalid database.dsn")
	}
	cfg.Timeout = 2 * time.Second
	cfg.ReadTimeout = 5 * time.Second
	cfg.WriteTimeout = 5 * time.Second
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, nil, errors.New("invalid database connector")
	}
	db := sql.OpenDB(connector)
	err = database.ConfigurePool(db, database.PoolOptions{
		MaxOpen: opts.MaxOpen, MaxIdle: opts.MaxIdle,
		Lifetime: opts.Lifetime, IdleTimeout: opts.IdleTimeout,
	})
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, db.Close, nil
}
