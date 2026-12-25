package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	bundle "github.com/hyperf/hyperf-go/src"
)

type schemaType struct{ goName, ddl string }

var schemaTypes = map[string]schemaType{
	"int64":    {"int64", "BIGINT NOT NULL"},
	"uint64":   {"uint64", "BIGINT UNSIGNED NOT NULL"},
	"string":   {"string", "VARCHAR(255) NOT NULL"},
	"bool":     {"bool", "BOOLEAN NOT NULL"},
	"time":     {"time.Time", "DATETIME(6) NOT NULL"},
	"nulltime": {"sql.NullTime", "DATETIME(6) NULL"},
	"bytes":    {"[]byte", "BLOB NOT NULL"},
}

var (
	sqlName     = regexp.MustCompile("^[a-z][a-z0-9]*(_[a-z0-9]+)*$")
	modelName   = regexp.MustCompile("^[A-Z][a-zA-Z0-9]*$")
	versionName = regexp.MustCompile("^v([1-9][0-9]*)[.]go$")
)

type column struct {
	name, field string
	schemaType
}

func parseSchema(table, spec string) ([]column, error) {
	if len(table) > 64 || !sqlName.MatchString(table) {
		return nil, fmt.Errorf("invalid table %q", table)
	}
	var cols []column
	fields := map[string]bool{}
	for i, s := range strings.Split(spec, ",") {
		name, kind, _ := strings.Cut(s, ":")
		typ, ok := schemaTypes[kind]
		if !ok || len(name) > 64 || !sqlName.MatchString(name) {
			return nil, fmt.Errorf("invalid column %q", s)
		}
		if i == 0 && kind != "int64" && kind != "uint64" && kind != "string" {
			return nil, errors.New("first column must be an int64, uint64 or string key")
		}
		parts := strings.Split(name, "_")
		for j, p := range parts {
			switch p {
			case "id", "url", "api", "uuid":
				parts[j] = strings.ToUpper(p)
			default:
				parts[j] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
		field := strings.Join(parts, "")
		if fields[field] {
			return nil, fmt.Errorf("duplicate Go field %s", field)
		}
		fields[field] = true
		cols = append(cols, column{name, field, typ})
	}
	if len(cols) < 2 {
		return nil, errors.New("provide a primary key and at least one other column")
	}
	return cols, nil
}

func renderModel(name, table string, cols []column) ([]byte, error) {
	var out strings.Builder
	fmt.Fprintf(&out, "package models\nimport (\n%q\n", bundle.Framework+"/src/database")
	var dest, columns, values []string
	var clock, nullable bool
	for i, c := range cols {
		clock = clock || c.goName == "time.Time"
		nullable = nullable || c.goName == "sql.NullTime"
		dest = append(dest, "&v."+c.field)
		if i > 0 {
			columns = append(columns, strconv.Quote(c.name))
			values = append(values, "v."+c.field)
		}
	}
	if clock {
		out.WriteString("\"time\"\n")
	}
	if nullable {
		out.WriteString("\"database/sql\"\n")
	}
	fmt.Fprintf(&out, ")\ntype %s struct {\n", name)
	for _, c := range cols {
		fmt.Fprintf(&out, "%s %s `json:%q`\n", c.field, c.goName, c.name)
	}
	fmt.Fprintf(&out, `}

func %[1]sModel() database.Model[%[1]s] {
 return database.Model[%[1]s]{
  Table:%[2]q,Key:%[3]q,Columns:[]string{%[4]s},
  Values:func(v %[1]s)[]any{return []any{%[5]s}},
  Dest:func(v *%[1]s)[]any{return []any{%[6]s}},
 }
}
func %[1]sRepository() (database.Repository[%[1]s],error){
 return database.NewRepository(%[1]sModel())
}
`, name, table, cols[0].name, strings.Join(columns, ","), strings.Join(values, ","), strings.Join(dest, ","))
	return format.Source([]byte(out.String()))
}

func renderMigration(version uint64, table string, cols []column) ([]byte, error) {
	var defs []string
	for i, c := range cols {
		ddl := "`" + c.name + "` " + c.ddl
		if i == 0 {
			ddl += " PRIMARY KEY"
		}
		defs = append(defs, ddl)
	}
	up := "CREATE TABLE `" + table + "` (" + strings.Join(defs, ", ") + ") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"
	return migrationSource(version, table, up)
}

func migrationSource(version uint64, table, up string) ([]byte, error) {
	down := "DROP TABLE `" + table + "`"
	code := fmt.Sprintf(`package migrations
import %q
func V%d() database.Migration {
 return database.Migration{Version:%d, Up:%q, Down:%q}
}
`, bundle.Framework+"/src/database", version, version, up, down)
	return format.Source([]byte(code))
}

// Retain the server's column and index definitions, but never export the
// current sequence counter. Refuse unrecognized table options rather than
// copying storage locations, partitions or other deployment settings.
var innodbOptions = regexp.MustCompile(`\n\) ENGINE=InnoDB( AUTO_INCREMENT=[0-9]+)?( DEFAULT CHARSET=[a-zA-Z0-9_]+( COLLATE=[a-zA-Z0-9_]+)?)$`)

func migrationDDL(table, ddl string) (string, error) {
	if !sqlName.MatchString(table) || len(table) > 64 || !strings.HasPrefix(ddl, "CREATE TABLE `"+table+"` (\n") {
		return "", errors.New("expected a MySQL base table")
	}
	match := innodbOptions.FindStringSubmatchIndex(ddl)
	if match == nil || strings.ContainsAny(ddl, ";\x00") || strings.Contains(ddl, "/*") {
		return "", errors.New("unsupported MySQL DDL or table options")
	}
	if match[2] >= 0 {
		ddl = ddl[:match[2]] + ddl[match[3]:]
	}
	return ddl, nil
}

func migrationFromMySQL(args []string, dsn string) error {
	if len(args) < 2 || len(args) > 3 || !sqlName.MatchString(args[1]) || len(args[1]) > 64 {
		return errors.New(usage)
	}
	project := "."
	if len(args) == 3 {
		project = args[2]
		if strings.HasPrefix(project, "-") {
			return errors.New(usage)
		}
	}
	version, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil || version == 0 || strconv.FormatUint(version, 10) != args[0] {
		return errors.New("expected a positive canonical migration version")
	}
	table := args[1]
	raw, err := inspectMySQL(table, dsn, true)
	if err != nil {
		return err
	}
	var create string
	if json.Unmarshal(raw, &create) != nil {
		return errors.New("invalid table definition")
	}
	up, err := migrationDDL(table, create)
	if err != nil {
		return err
	}
	code, err := migrationSource(version, table, up)
	if err != nil {
		return err
	}
	return writeSchema(project, "migrations", "v"+args[0]+".go", version, code)
}

func makeSchema(args []string) error {
	if len(args) < 4 || len(args) > 5 {
		return errors.New(usage)
	}
	project := "."
	if len(args) == 5 {
		project = args[4]
	}
	kind, name, table := args[0], args[1], args[2]
	cols, err := parseSchema(table, args[3])
	if err != nil {
		return err
	}
	var version uint64
	var filename string
	var code []byte
	switch kind {
	case "model":
		if !modelName.MatchString(name) {
			return fmt.Errorf("invalid model name %q", name)
		}
		filename = strings.ToLower(name) + "_model.go"
		code, err = renderModel(name, table, cols)
	case "migration":
		version, err = strconv.ParseUint(name, 10, 64)
		if err != nil || version == 0 || strconv.FormatUint(version, 10) != name {
			return errors.New("expected a positive canonical migration version")
		}
		filename = "v" + name + ".go"
		code, err = renderMigration(version, table, cols)
	default:
		return errors.New(usage)
	}
	if err != nil {
		return err
	}
	return writeSchema(project, kind+"s", filename, version, code)
}

// Build an overlay before publishing the file with a no-replace hard link.
// The destination and temporary file are both relative to the selected package.
func writeSchema(project, pkg, filename string, version uint64, code []byte) error {
	project, err := filepath.Abs(project)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return err
	}
	defer root.Close()
	if info, e := root.Lstat("go.mod"); e != nil || !info.Mode().IsRegular() {
		return errors.New("expected a module root with go.mod")
	}
	if err = root.Mkdir(pkg, 0755); err == nil {
		defer root.Remove(pkg) // succeeds only if still empty
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if info, e := root.Lstat(pkg); e != nil || !info.IsDir() {
		return fmt.Errorf("expected a real %s directory", pkg)
	}
	dir, err := root.OpenRoot(pkg)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.Mkdir(".hf-make", 0700); err != nil {
		return fmt.Errorf("cannot stage in %s: %w", pkg, err)
	}
	defer dir.Remove(".hf-make")
	if _, e := dir.Lstat(filename); !errors.Is(e, fs.ErrNotExist) {
		return fmt.Errorf("refusing to replace %s/%s", pkg, filename)
	}
	if version > 0 {
		entries, e := fs.ReadDir(dir.FS(), ".")
		if e != nil {
			return e
		}
		for _, f := range entries {
			if m := versionName.FindStringSubmatch(f.Name()); m != nil {
				if n, e := strconv.ParseUint(m[1], 10, 64); e != nil || n >= version {
					return fmt.Errorf("version must follow %s", f.Name())
				}
			}
		}
	}
	target := filepath.Join(project, pkg, filename)
	tmp := filepath.Join(".hf-make", "source.go")
	mapping := filepath.Join(".hf-make", "overlay.json")
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {target: filepath.Join(project, pkg, tmp)}})
	if err != nil {
		return err
	}
	for path, content := range map[string][]byte{tmp: code, mapping: overlay} {
		f, e := dir.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			return e
		}
		defer dir.Remove(path)
		_, e = f.Write(content)
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
	}
	if _, err = goOutput(project, "build", "-mod=readonly", "-buildvcs=false", "-overlay", filepath.Join(project, pkg, mapping), "./"+pkg); err != nil {
		return err
	}
	if err = dir.Link(tmp, filename); err != nil {
		return err
	}
	fmt.Println("created", target)
	return nil
}
