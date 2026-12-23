// Command lightdb exercises the same fixture as Hyperf DB, using database/sql.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	_ "github.com/go-sql-driver/mysql"
	"os"
	"regexp"
	"time"
)

type record struct {
	ID     int64   `json:"id"`
	Note   *string `json:"note"`
	Amount string  `json:"amount"`
	Label  string  `json:"label"`
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

type scanner interface{ Scan(...any) error }

func scan(r scanner) (v record) { must(r.Scan(&v.ID, &v.Note, &v.Amount, &v.Label)); return }
func main() {
	name := os.Getenv("M3_LIGHT_TABLE")
	if !regexp.MustCompile(`^m3_light_[a-f0-9]{16}$`).MatchString(name) {
		panic("invalid test table")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := sql.Open("mysql", "m3:m3test@tcp(127.0.0.1:13306)/m3test?charset=utf8mb4&timeout=3s")
	must(err)
	defer db.Close()
	db.SetMaxOpenConns(2)
	read := func() []record {
		rows, err := db.QueryContext(ctx, "SELECT id,note,amount,label FROM "+name+" ORDER BY id")
		must(err)
		defer rows.Close()
		var out []record
		for rows.Next() {
			out = append(out, scan(rows))
		}
		must(rows.Err())
		return out
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	switch os.Args[1] {
	case "read":
		must(enc.Encode(read()))
		return
	case "test":
	default:
		panic("expected read or test")
	}
	_, err = db.ExecContext(ctx, "CREATE TABLE "+name+" (id INT PRIMARY KEY AUTO_INCREMENT,note VARCHAR(40) NULL,amount DECIMAL(20,4) NOT NULL,label VARCHAR(50) NOT NULL) ENGINE=InnoDB")
	must(err)
	out := map[string]any{}
	insert := "INSERT INTO " + name + "(note,amount,label) VALUES(?,?,?)"
	res, err := db.ExecContext(ctx, insert, nil, "12345678901234.5600", "中文 O'Neil")
	must(err)
	out["insert_id"], err = res.LastInsertId()
	must(err)
	out["initial"] = scan(db.QueryRowContext(ctx, "SELECT id,note,amount,label FROM "+name+" WHERE id=?", 1))
	tx, err := db.BeginTx(ctx, nil)
	must(err)
	defer tx.Rollback()
	var start, end int64
	must(tx.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&start))
	res, err = tx.ExecContext(ctx, "UPDATE "+name+" SET note=? WHERE id=?", "rollback", 1)
	must(err)
	out["affected"], err = res.RowsAffected()
	must(err)
	var inside string
	note := "SELECT note FROM " + name + " WHERE id=?"
	must(tx.QueryRowContext(ctx, note, 1).Scan(&inside))
	out["inside"] = inside
	must(tx.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&end))
	out["same_connection"] = start == end
	must(tx.Rollback())
	var after *string
	must(db.QueryRowContext(ctx, note, 1).Scan(&after))
	out["after_rollback"] = after
	tx, err = db.BeginTx(ctx, nil)
	must(err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "UPDATE "+name+" SET label=? WHERE id=?", "committed", 1)
	must(err)
	_, err = tx.ExecContext(ctx, insert, "", "0.0000", "empty")
	must(err)
	must(tx.Commit())
	var noID int64
	err = db.QueryRowContext(ctx, "SELECT id FROM "+name+" WHERE id=?", 999).Scan(&noID)
	if !errors.Is(err, sql.ErrNoRows) {
		panic("missing row did not produce ErrNoRows")
	}
	out["missing"] = nil
	out["rows"] = read()
	if db.Stats().InUse != 0 {
		panic("leaked rows")
	}
	must(enc.Encode(out))
}
