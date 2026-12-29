package skills

import (
	"io/fs"
	"strings"

	catalog "github.com/hyperf/hf/skills"
)

func Builtin() (Bundle, error) {
	bootstrap := catalog.Files()
	data, err := fs.ReadFile(bootstrap, "catalog.version")
	if err != nil {
		return Bundle{}, err
	}
	b := Bundle{Version: strings.TrimSpace(string(data)), Files: map[string][]byte{}}
	err = fs.WalkDir(bootstrap, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || path == "catalog.version" {
			return err
		}
		data, err := fs.ReadFile(bootstrap, path)
		if err != nil {
			return err
		}
		b.Files[path] = data
		return nil
	})
	if err != nil {
		return Bundle{}, err
	}
	return b, ValidateBundle(b)
}
