// Package bundle embeds only the local runtime, keeping new projects relocatable.
package bundle

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed runtime.mod LICENSE.hyperf application/*.go aspect/*.go config/*.go contextx/*.go di/*.go event/*.go kernel/*.go provider/*.go web/*.go pipeline/*.go templates
//go:embed governance/*.go telemetry/*.go protocol/*.go rpc/*.go discovery/*.go configcenter/*.go httpclient/*.go
//go:embed queue/*.go dag/*.go task/*.go process/*.go
//go:embed watcher/*.go carbon/*.go constants/*.go rpn/*.go translation/*.go view/*.go viewengine/*.go swagger/*.go filesystem/*.go elasticsearch/*.go scout/*.go data/tx.go
var sources embed.FS
var moduleName = regexp.MustCompile("^[A-Za-z0-9_-]+([./][A-Za-z0-9_-]+)*$")

func Create(root, module string) error {
	if !moduleName.MatchString(module) || module == "github.com/huangdijia/hyperf-go" {
		return fmt.Errorf("invalid or reserved module path %q", module)
	}
	if err := os.Mkdir(root, 0755); err != nil {
		return fmt.Errorf("choose a new directory: %w", err)
	}
	return fs.WalkDir(sources, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := sources.ReadFile(path)
		if err != nil {
			return err
		}
		target := "framework/src/" + path
		if path == "runtime.mod" {
			target = "framework/go.mod"
		}
		if path == "LICENSE.hyperf" {
			target = "framework/LICENSE.hyperf"
		}
		if s, ok := strings.CutPrefix(path, "templates/"); ok {
			target = strings.TrimSuffix(s, ".tmpl")
			data = bytes.ReplaceAll(data, []byte("{{module}}"), []byte(module))
			if strings.HasSuffix(target, ".go") {
				data, err = format.Source(data)
				if err != nil {
					return fmt.Errorf("%s: %w", target, err)
				}
			}
		}
		target = filepath.Join(root, target)
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	})
}
