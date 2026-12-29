package skills

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
)

const archiveManifestName = "manifest.json"

type archiveManifest struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

// BuildArchive writes a reproducible release ZIP. Only regular Markdown
// files and the content manifest are needed. No filesystem metadata is copied.
func BuildArchive(b Bundle) ([]byte, error) {
	if err := ValidateBundle(b); err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	add := func(name string, content []byte) error {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0644)
		file, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = file.Write(content)
		return err
	}
	manifest := archiveManifest{Version: b.Version, Files: make(map[string]string, len(b.Files))}
	for _, name := range slices.Sorted(maps.Keys(b.Files)) {
		content := b.Files[name]
		manifest.Files[name] = sourceHash(content)
		if err := add(name, content); err != nil {
			return nil, err
		}
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	if err := add(archiveManifestName, data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if buffer.Len() > maxArchive {
		return nil, errors.New("HF skills ZIP exceeds size limit")
	}
	return buffer.Bytes(), nil
}

func archiveEntry(file *zip.File, remaining int) ([]byte, error) {
	// Extra records can encode Unix links or alternative names. The format
	// deliberately needs no optional metadata, encryption or executable bits.
	if file.Mode()&^0o666 != 0 || len(file.Extra) != 0 || file.Flags&^0x080e != 0 ||
		(file.Method != zip.Deflate && file.Method != zip.Store) {
		return nil, errors.New("unsupported HF skills ZIP entry or permissions")
	}
	limit := min(MaxFile, remaining)
	if file.UncompressedSize64 == 0 || file.UncompressedSize64 > uint64(limit) {
		return nil, errors.New("invalid HF skills ZIP entry size")
	}
	reader, err := file.Open()
	if err != nil {
		return nil, errors.New("invalid HF skills ZIP entry")
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil || uint64(len(body)) != file.UncompressedSize64 {
		return nil, errors.New("damaged or oversized HF skills ZIP entry")
	}
	return body, nil
}

// verifyArchive reads into bounded memory and never extracts archive paths.
func verifyArchive(release Release, data []byte) (Bundle, error) {
	if len(data) > maxArchive || int64(len(data)) != release.Size || sourceHash(data) != release.SHA256 {
		return Bundle{}, errors.New("HF skills ZIP length or SHA-256 mismatch")
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) < 2 || len(reader.File) > MaxFiles+1 {
		return Bundle{}, errors.New("invalid HF skills ZIP or file count")
	}
	var manifest archiveManifest
	b := Bundle{Version: release.Version, Files: make(map[string][]byte)}
	names := map[string]bool{}
	offsets := map[int64]bool{}
	remaining := MaxBytes
	for _, file := range reader.File {
		name := file.Name
		folded := strings.ToLower(name)
		offset, err := file.DataOffset()
		if err != nil || offsets[offset] || names[folded] || (name != archiveManifestName && !ValidPath(name)) {
			return Bundle{}, errors.New("unsafe or duplicate HF skills ZIP entry")
		}
		names[folded], offsets[offset] = true, true
		if name == archiveManifestName {
			raw, err := archiveEntry(file, MaxFile)
			if err != nil || !sourceJSON(raw, &manifest) {
				return Bundle{}, errors.New("invalid HF skills ZIP manifest")
			}
			continue
		}
		content, err := archiveEntry(file, remaining)
		if err != nil {
			return Bundle{}, err
		}
		remaining -= len(content)
		b.Files[name] = content
	}
	if manifest.Version != release.Version || len(manifest.Files) != len(b.Files) {
		return Bundle{}, errors.New("HF skills manifest version or inventory mismatch")
	}
	for name, content := range b.Files {
		if manifest.Files[name] != sourceHash(content) {
			return Bundle{}, errors.New("HF skills file SHA-256 mismatch")
		}
	}
	if err := ValidateBundle(b); err != nil {
		return Bundle{}, err
	}
	return b, nil
}
