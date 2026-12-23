// Command sqlserver compares a small subset of Hyperf SQL text generation.
// This executable has no database driver and never opens a network connection.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type fixture struct {
	Name           string
	Columns, Order []string
	Limit, Offset  int
	Where, Insert  [][]any
	ODBC           bool
}
type plan struct {
	SQL      string `json:"sql"`
	Params   []any  `json:"params"`
	Identity string `json:"identity,omitempty"`
	StubID   int64  `json:"stub_id,omitempty"`
}

func quote(name string) string {
	pieces := strings.Split(name, ".")
	for i, part := range pieces {
		if part != "*" {
			pieces[i] = "[" + strings.ReplaceAll(part, "]", "]]") + "]"
		}
	}
	return strings.Join(pieces, ".")
}
func compile(f fixture) plan {
	p := plan{Params: []any{}}
	table := quote("dbo.orders")
	var cols []string
	if len(f.Insert) > 0 {
		var args []string
		for _, pair := range f.Insert {
			cols = append(cols, quote(pair[0].(string)))
			args = append(args, "?")
			p.Params = append(p.Params, pair[1])
		}
		p.SQL = "insert into " + table + " (" + strings.Join(cols, ", ") + ") values (" + strings.Join(args, ", ") + ")"
		p.Identity = "PDO.lastInsertId"
		if f.ODBC {
			p.Identity = "SELECT CAST(COALESCE(SCOPE_IDENTITY(), @@IDENTITY) AS int) AS insertid"
		}
		// Same fixture as the PHP recording adapter. No driver is called.
		value, err := strconv.ParseInt("42", 10, 64)
		if err != nil {
			panic(err)
		}
		p.StubID = value
		return p
	}
	for _, name := range f.Columns {
		cols = append(cols, quote(name))
	}
	p.SQL = "select "
	if f.Offset == 0 && f.Limit > 0 {
		p.SQL += fmt.Sprintf("top %d ", f.Limit)
	}
	p.SQL += strings.Join(cols, ", ") + " from " + table
	var where, orders []string
	for _, clause := range f.Where {
		name, op, v := quote(clause[0].(string)), clause[1].(string), clause[2]
		switch op {
		case "=", "<", ">=":
		default:
			panic("unexpected fixture operator")
		}
		if v == nil && op == "=" {
			where = append(where, name+" is null")
			continue
		}
		where = append(where, name+" "+op+" ?")
		p.Params = append(p.Params, v)
	}
	if len(where) > 0 {
		p.SQL += " where " + strings.Join(where, " and ")
	}
	for _, name := range f.Order {
		orders = append(orders, quote(name)+" desc")
	}
	if f.Offset > 0 && len(orders) == 0 {
		orders = []string{"(SELECT 0)"}
	}
	if len(orders) > 0 {
		p.SQL += " order by " + strings.Join(orders, ", ")
	}
	if f.Offset > 0 {
		p.SQL += fmt.Sprintf(" offset %d rows", f.Offset)
		if f.Limit > 0 {
			p.SQL += fmt.Sprintf(" fetch next %d rows only", f.Limit)
		}
	}
	return p
}
func main() {
	in, err := os.Open("cases.json")
	if err != nil {
		panic(err)
	}
	defer in.Close()
	decoder := json.NewDecoder(in)
	decoder.UseNumber()
	var cases []fixture
	if err = decoder.Decode(&cases); err != nil {
		panic(err)
	}
	out := map[string]plan{}
	for _, f := range cases {
		out[f.Name] = compile(f)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err = enc.Encode(out); err != nil {
		panic(err)
	}
}
