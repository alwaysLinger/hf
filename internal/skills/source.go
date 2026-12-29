package skills

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/mod/semver"
)

const (
	IndexFormat = "hf-skills/v1"
	Protocol    = 1
	MaxOffline  = 8 << 20
	maxIndex    = 256 << 10
	maxArchive  = MaxBytes + (1 << 20)
)

// Index is the signed payload. Sequence advances even when only the expiry changes.
type Index struct {
	Format   string    `json:"format"`
	Sequence uint64    `json:"sequence"`
	Expires  time.Time `json:"expires"`
	Releases []Release `json:"releases"`
}

// Release identifies hf-skills-VERSION.zip in the index directory. No URL
// from a release can override the trusted origin or receive its credentials.
type Release struct {
	Version     string `json:"version"`
	MinProtocol int    `json:"min_protocol"`
	MaxProtocol int    `json:"max_protocol"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Notes       string `json:"notes,omitempty"`
}

// Floor pins the last accepted index, not the installed version. An explicit
// version pin can select an older release from a current index.
type Floor struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

type Selection struct {
	Release
	Floor
	index  string
	origin string
}

type signedIndex struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

type offlinePackage struct {
	Index   []byte `json:"index"`
	Version string `json:"version"`
	Archive []byte `json:"archive"`
}

var (
	ErrIncompatible = errors.New("no compatible HF skills release for installer protocol 1. Upgrade hf or pin a compatible release")
	ErrReplay       = errors.New("replayed or conflicting HF skills index")
	ErrExpired      = errors.New("HF skills index expired. Obtain a current signed index")
)

func sourceHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Both signed metadata and local envelopes must have one interpretation.
// encoding/json would otherwise silently merge duplicate object members.
func uniqueFields(d *json.Decoder, depth int) bool {
	token, err := d.Token()
	if err != nil || depth > 4 {
		return false
	}
	delim, nested := token.(json.Delim)
	if !nested {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, err := d.Token()
			name, ok := key.(string)
			name = strings.ToLower(name)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
		}
		if !uniqueFields(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func sourceJSON(data []byte, dst any) bool {
	if !utf8.Valid(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil {
		return false
	}
	scan := json.NewDecoder(bytes.NewReader(data))
	scan.UseNumber()
	if !uniqueFields(scan, 0) {
		return false
	}
	_, err := scan.Token()
	return err == io.EOF
}

func validIndex(idx Index) bool {
	if idx.Format != IndexFormat || idx.Sequence == 0 || idx.Expires.IsZero() || len(idx.Releases) == 0 || len(idx.Releases) > 512 {
		return false
	}
	seen := make(map[string]bool, len(idx.Releases))
	for _, r := range idx.Releases {
		v := "v" + r.Version
		if len(r.Version) > 64 || semver.Canonical(v) != v || seen[v] ||
			r.MinProtocol < 1 || r.MaxProtocol < r.MinProtocol || r.Size <= 0 || r.Size > maxArchive ||
			len(r.SHA256) != 64 || strings.ToLower(r.SHA256) != r.SHA256 ||
			len(r.Notes) > 2048 || !utf8.ValidString(r.Notes) || strings.ContainsFunc(r.Notes, unicode.IsControl) {
			return false
		}
		if _, err := hex.DecodeString(r.SHA256); err != nil {
			return false
		}
		seen[v] = true
	}
	return true
}

// SignIndex is for a publisher with an explicitly supplied key. Sign the exact
// payload bytes, so verification never depends on re-marshalling JSON.
func SignIndex(idx Index, key ed25519.PrivateKey) ([]byte, error) {
	if !validIndex(idx) || len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid HF skills index or signing key")
	}
	payload, err := json.Marshal(idx)
	if err != nil {
		return nil, errors.New("invalid HF skills index")
	}
	data, err := json.Marshal(signedIndex{Payload: payload, Signature: ed25519.Sign(key, payload)})
	if err != nil || len(data) > maxIndex {
		return nil, errors.New("invalid or oversized signed HF skills index")
	}
	return data, nil
}

func (s Source) selectRelease(raw []byte, version string, floor Floor) (Selection, error) {
	var signed signedIndex
	if len(raw) > maxIndex || len(s.Key) != ed25519.PublicKeySize || !sourceJSON(raw, &signed) ||
		!ed25519.Verify(s.Key, signed.Payload, signed.Signature) {
		return Selection{}, errors.New("untrusted HF skills index or signature")
	}
	var idx Index
	if !sourceJSON(signed.Payload, &idx) || !validIndex(idx) {
		return Selection{}, errors.New("invalid HF skills index format or release metadata")
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	if !now().Before(idx.Expires) {
		return Selection{}, ErrExpired
	}
	record := Floor{Sequence: idx.Sequence, Hash: sourceHash(signed.Payload)}
	if idx.Sequence < floor.Sequence || idx.Sequence == floor.Sequence && record.Hash != floor.Hash {
		return Selection{}, ErrReplay
	}
	var selected Release
	found := false
	for _, r := range idx.Releases {
		if !ValidVersion(r.Version) || version != "" && version != r.Version {
			continue
		}
		found = true
		if r.MinProtocol <= Protocol && Protocol <= r.MaxProtocol && semver.Compare("v"+r.Version, "v"+selected.Version) > 0 {
			selected = r
		}
	}
	if !found && version != "" {
		return Selection{}, errors.New("requested HF skills version not found in signed index")
	}
	if selected.Version == "" {
		return Selection{}, ErrIncompatible
	}
	return Selection{Release: selected, Floor: record, index: string(raw)}, nil
}

// Offline packages publisher bytes for transport. Only Open verifies trust.
func Offline(index []byte, version string, archive []byte) ([]byte, error) {
	if len(index) == 0 || len(index) > maxIndex || len(archive) == 0 || len(archive) > maxArchive || !ValidVersion(version) {
		return nil, errors.New("invalid offline HF skills package")
	}
	return json.Marshal(offlinePackage{Index: index, Version: version, Archive: archive})
}

// Open revalidates the signature, freshness, pin and all file contents without
// consulting a network endpoint or trusting the cache file's name.
func (s Source) Open(data []byte, version string, floor Floor) (Bundle, Selection, error) {
	var p offlinePackage
	if len(data) > MaxOffline || !sourceJSON(data, &p) || !ValidVersion(p.Version) || version != "" && p.Version != version {
		return Bundle{}, Selection{}, errors.New("invalid offline HF skills package or version mismatch")
	}
	selected, err := s.selectRelease(p.Index, p.Version, floor)
	if err != nil {
		return Bundle{}, Selection{}, err
	}
	bundle, err := verifyArchive(selected.Release, p.Archive)
	if err != nil {
		return Bundle{}, Selection{}, err
	}
	return bundle, selected, nil
}

// Read bounds disk reads and rejects symbolic links and hard-linked packages.
func (s Source) Read(path, version string, floor Floor) (Bundle, Selection, error) {
	invalid := errors.New("expected a regular HF skills package without links and within the size limit")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxOffline {
		return Bundle{}, Selection{}, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return Bundle{}, Selection{}, invalid
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !singleLink(f, actual) {
		return Bundle{}, Selection{}, invalid
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxOffline+1))
	if err != nil || int64(len(data)) != info.Size() {
		return Bundle{}, Selection{}, invalid
	}
	return s.Open(data, version, floor)
}

// Check downloads only the index, including for an exact version request.
func (s Source) Check(ctx context.Context, version string, floor Floor) (Selection, error) {
	if version != "" && !ValidVersion(version) {
		return Selection{}, errors.New("expected an exact stable HF skills version X.Y.Z")
	}
	if len(s.Key) != ed25519.PublicKeySize {
		return Selection{}, errors.New("no trusted HF skills public key configured")
	}
	raw, err := s.download(ctx, "", maxIndex)
	if err != nil {
		return Selection{}, err
	}
	selected, err := s.selectRelease(raw, version, floor)
	if err != nil {
		return Selection{}, err
	}
	selected.origin = s.URL
	return selected, nil
}

// Fetch accepts only a selection checked against this same endpoint and key.
// The returned offline file may be cached only after a successful operation.
func (s Source) Fetch(ctx context.Context, selection Selection) (Bundle, []byte, error) {
	signed := []byte(selection.index)
	current, err := s.selectRelease(signed, selection.Version, selection.Floor)
	if err != nil {
		return Bundle{}, nil, err
	}
	if selection.origin == "" || s.URL != selection.origin || current.Release != selection.Release || current.Floor != selection.Floor {
		return Bundle{}, nil, errors.New("changed HF skills selection or source")
	}
	data, err := s.download(ctx, "hf-skills-"+selection.Version+".zip", selection.Size)
	if err != nil {
		return Bundle{}, nil, err
	}
	packed, err := Offline(signed, selection.Version, data)
	if err != nil {
		return Bundle{}, nil, err
	}
	bundle, _, err := s.Open(packed, selection.Version, selection.Floor)
	if err != nil {
		return Bundle{}, nil, err
	}
	return bundle, packed, nil
}
