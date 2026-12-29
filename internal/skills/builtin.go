package skills

import (
	"embed"
	"io/fs"
	"strings"
)

// Only the CLI imports the catalog. It never enters a generated application's runtime.
//
//go:embed catalog catalog.version
var bootstrap embed.FS

func Builtin() (Bundle, error) {
	data, err := bootstrap.ReadFile("catalog.version")
	if err != nil {
		return Bundle{}, err
	}
	b := Bundle{Version: strings.TrimSpace(string(data)), Files: map[string][]byte{}}
	err = fs.WalkDir(bootstrap, "catalog", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := bootstrap.ReadFile(path)
		if err != nil {
			return err
		}
		b.Files[strings.TrimPrefix(path, "catalog/")] = data
		return nil
	})
	if err != nil {
		return Bundle{}, err
	}
	return b, ValidateBundle(b)
}
