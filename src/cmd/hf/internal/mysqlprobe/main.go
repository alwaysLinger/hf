// mysqlprobe is embedded as source in hf. Only this temporary program links
// the driver and receives the DSN. Return no connection errors to the caller.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hyperf-go/src/cmd/hf/internal/mysqlmeta"
)

// Use the actual PRIMARY constraint. COLUMN_KEY can show PRI for a unique
// non-null key on a table without a primary key.
const inspect = `SELECT c.column_name, c.data_type, c.column_type, c.is_nullable, c.extra,
       k.column_name IS NOT NULL
FROM information_schema.columns AS c
JOIN information_schema.tables AS t
  ON t.table_schema=c.table_schema AND t.table_name=c.table_name
LEFT JOIN information_schema.key_column_usage AS k
  ON k.table_schema=c.table_schema AND k.table_name=c.table_name
  AND k.column_name=c.column_name AND k.constraint_name='PRIMARY'
WHERE t.table_type='BASE TABLE'
  AND CAST(c.table_schema AS BINARY)=CAST(DATABASE() AS BINARY)
  AND CAST(c.table_name AS BINARY)=CAST(? AS BINARY)
ORDER BY c.ordinal_position`

func probe(table string, ddl bool, input io.Reader, output io.Writer) error {
	raw, err := io.ReadAll(input)
	if err != nil {
		return err
	}
	dsn, err := mysql.ParseDSN(string(raw))
	if err != nil || dsn.DBName == "" || (dsn.Net != "tcp" && dsn.Net != "unix") ||
		dsn.MultiStatements || dsn.AllowAllFiles || dsn.AllowCleartextPasswords || dsn.AllowOldPasswords ||
		len(dsn.Params) != 0 || dsn.AllowFallbackToPlaintext || (dsn.TLS != nil && dsn.TLS.InsecureSkipVerify) {
		return errors.New("invalid MySQL configuration")
	}
	// Copy only connection details. Do not run session SQL from DSN options.
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.DBName = dsn.User, dsn.Passwd, dsn.DBName
	cfg.Net, cfg.Addr, cfg.TLS = dsn.Net, dsn.Addr, dsn.TLS
	cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = 5*time.Second, 5*time.Second, 5*time.Second
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return err
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if ddl {
		if !regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$").MatchString(table) {
			return errors.New("invalid table")
		}
		var name, create string
		if err := db.QueryRowContext(ctx, "SHOW CREATE TABLE `"+table+"`").Scan(&name, &create); err != nil {
			return err
		}
		if table != name {
			return errors.New("unexpected table")
		}
		return json.NewEncoder(output).Encode(create)
	}
	rows, err := db.QueryContext(ctx, inspect, table)
	if err != nil {
		return err
	}
	defer rows.Close()
	var fields []mysqlmeta.Column
	for rows.Next() {
		var c mysqlmeta.Column
		if err := rows.Scan(&c.Name, &c.DataType, &c.ColumnType, &c.Nullable, &c.Extra, &c.Primary); err != nil {
			return err
		}
		fields = append(fields, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(fields)
}

func main() {
	ddl := len(os.Args) == 3 && os.Args[2] == "--ddl"
	if !ddl && len(os.Args) != 2 || probe(os.Args[1], ddl, os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
}
