// Package skills provides the same HF skill files used by the CLI and repository installers.
package skills

import (
	"embed"
	"io/fs"
)

//go:embed catalog.version hf-assistant
var catalog embed.FS

// Files returns the read-only catalog.version and hf-assistant directory.
func Files() fs.FS {
	return catalog
}
