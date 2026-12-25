package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hyperf/hyperf-go/src/cmd/hf/internal/mysqlmeta"
)

//go:embed internal/mysqlprobe/main.go internal/mysqlprobe/probe.mod internal/mysqlprobe/probe.sum internal/mysqlmeta/column.go
var mysqlSource embed.FS

const schemaDSN = "HF_MYSQL_DSN"

// Build the pinned driver outside both the hf dependency graph and the
// application. Only the probe receives the DSN, on stdin, after the build.
func inspectMySQL(table, dsn string, ddl bool) ([]byte, error) {
	if dsn == "" {
		return nil, errors.New("set HF_MYSQL_DSN to inspect a MySQL table")
	}
	dir, err := os.MkdirTemp("", "hf-inspect-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.Mkdir(filepath.Join(dir, "mysqlmeta"), 0700); err != nil {
		return nil, err
	}
	for file, source := range map[string]string{
		"go.mod": "mysqlprobe/probe.mod", "go.sum": "mysqlprobe/probe.sum",
		"main.go": "mysqlprobe/main.go", "mysqlmeta/column.go": "mysqlmeta/column.go",
	} {
		data, err := mysqlSource.ReadFile("internal/" + source)
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, "probe")
	build := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-o", path, ".")
	build.Dir = dir
	build.Env = append(build.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=",
		"GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if err = build.Run(); err != nil {
		return nil, fmt.Errorf("build MySQL inspector (check Go and driver cache): %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, table)
	if ddl {
		cmd.Args = append(cmd.Args, "--ddl")
	}
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(dsn)
	raw, err := cmd.Output()
	if err != nil {
		return nil, errors.New("MySQL inspection failed (check HF_MYSQL_DSN, connectivity and metadata permissions)")
	}
	return raw, nil
}

func inspectTable(table, dsn string) ([]mysqlmeta.Column, error) {
	raw, err := inspectMySQL(table, dsn, false)
	if err != nil {
		return nil, err
	}
	var cols []mysqlmeta.Column
	if json.Unmarshal(raw, &cols) != nil {
		return nil, errors.New("invalid MySQL metadata")
	}
	return cols, nil
}

func mysqlType(c mysqlmeta.Column, asBool bool) string {
	switch strings.ToLower(c.Extra) {
	case "", "default_generated":
	case "auto_increment":
		if !c.Primary {
			return ""
		}
	default:
		return ""
	}
	if c.Nullable == "YES" && !c.Primary && !asBool {
		switch c.DataType {
		case "date", "datetime", "timestamp":
			return "nulltime"
		}
	}
	if c.Nullable != "NO" {
		return ""
	}
	// MySQL BOOLEAN has the same metadata as an ordinary TINYINT(1).
	if asBool {
		if c.DataType == "tinyint" && !c.Primary {
			return "bool"
		}
		return ""
	}
	switch c.DataType {
	case "tinyint", "smallint", "mediumint", "int", "bigint":
		if strings.Contains(c.ColumnType, "unsigned") {
			return "uint64"
		}
		return "int64"
	case "varchar", "char", "text", "tinytext", "mediumtext", "longtext":
		return "string"
	case "datetime", "timestamp", "date":
		return "time"
	case "binary", "varbinary", "blob", "tinyblob", "mediumblob", "longblob":
		return "bytes"
	}
	return ""
}

func mysqlSpec(cols []mysqlmeta.Column, bools []string) (string, error) {
	if len(cols) == 0 {
		return "", errors.New("MySQL base table missing or not visible")
	}
	flags := map[string]bool{}
	for _, b := range bools {
		if !sqlName.MatchString(b) || flags[b] {
			return "", errors.New("invalid or duplicate --bool column")
		}
		flags[b] = true
	}
	var key string
	var rest []string
	for _, c := range cols {
		if !sqlName.MatchString(c.Name) || len(c.Name) > 64 {
			return "", errors.New("unsupported column name")
		}
		kind := mysqlType(c, flags[c.Name])
		if kind == "" {
			return "", fmt.Errorf("unsupported mapping for column %s (%s)", c.Name, c.DataType)
		}
		delete(flags, c.Name)
		spec := c.Name + ":" + kind
		if c.Primary {
			if key != "" {
				return "", errors.New("composite primary keys are unsupported")
			}
			key = spec
		} else {
			rest = append(rest, spec)
		}
	}
	if key == "" {
		return "", errors.New("a declared primary key is required")
	}
	if len(flags) != 0 {
		return "", errors.New("unknown --bool column")
	}
	return strings.Join(append([]string{key}, rest...), ","), nil
}

func fromMySQL(args []string, dsn string) error {
	if len(args) < 2 || !modelName.MatchString(args[0]) || !sqlName.MatchString(args[1]) || len(args[1]) > 64 {
		return errors.New(usage)
	}
	name, table, args := args[0], args[1], args[2:]
	var bools []string
	if len(args) > 0 && strings.HasPrefix(args[0], "--bool=") {
		bools = strings.Split(strings.TrimPrefix(args[0], "--bool="), ",")
		args = args[1:]
	}
	if len(args) > 1 || (len(args) > 0 && strings.HasPrefix(args[0], "-")) {
		return errors.New(usage)
	}
	cols, err := inspectTable(table, dsn)
	if err != nil {
		return err
	}
	spec, err := mysqlSpec(cols, bools)
	if err != nil {
		return err
	}
	return makeSchema(append([]string{"model", name, table, spec}, args...))
}
