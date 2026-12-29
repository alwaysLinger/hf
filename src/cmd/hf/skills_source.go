package main

import (
	"archive/zip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	bundle "github.com/hyperf/hf/src"
	"github.com/hyperf/hf/src/internal/skills"
	"golang.org/x/mod/sumdb/dirhash"
)

// The normal HF module is a bootstrap distribution channel. Resolve main to
// one exact module, never load its packages or invoke its generators.
func onlineModuleSkills(ctx context.Context) (skills.Bundle, string, error) {
	var empty skills.Bundle
	dir, err := os.MkdirTemp("", "hf-skills-*")
	if err != nil {
		return empty, "", err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", bundle.Framework+"@main")
	cmd.Dir = dir
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = append(cmd.Environ(), "GOWORK=off", "GO111MODULE=on", "GOTOOLCHAIN=local", "GOFLAGS=-modcacherw", "GOMODCACHE="+filepath.Join(dir, "cache"))
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return empty, "", ctx.Err()
	}
	if err != nil {
		return empty, "", errors.New("skills: cannot download HF main; check Go, network, module proxy and checksum settings")
	}
	var mod struct {
		Path, Version, Zip, Sum string
		Replace, Error          json.RawMessage
	}
	if json.Unmarshal(data, &mod) != nil || mod.Path != bundle.Framework || !exactHFVersion(mod.Version) || mod.Replace != nil ||
		mod.Error != nil || !strings.HasPrefix(mod.Zip, filepath.Join(dir, "cache")+string(filepath.Separator)) || !strings.HasPrefix(mod.Sum, "h1:") {
		return empty, "", errors.New("invalid HF skills module metadata")
	}
	b, err := moduleSkills(mod.Zip, mod.Version, mod.Sum)
	return b, mod.Version, err
}

func moduleSkills(path, version, sum string) (skills.Bundle, error) {
	var b skills.Bundle
	if !exactHFVersion(version) {
		return b, errors.New("expected an exact HF module version")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return b, err
	}
	defer archive.Close()
	// Verify the same open archive that supplies the skill contents.
	files := map[string]*zip.File{}
	names := make([]string, 0, len(archive.File))
	var expanded uint64
	for _, file := range archive.File {
		if files[file.Name] != nil || file.UncompressedSize64 > 16<<20-expanded {
			return b, errors.New("duplicate or oversized HF module entry")
		}
		expanded += file.UncompressedSize64
		names = append(names, file.Name)
		files[file.Name] = file
	}
	hash, err := dirhash.Hash1(names, func(name string) (io.ReadCloser, error) { return files[name].Open() })
	if err != nil || hash != sum {
		return b, errors.New("HF skills module checksum mismatch")
	}
	prefix := bundle.Framework + "@" + version + "/src/internal/skills/"
	b.Files = map[string][]byte{}
	total := 0
	for _, file := range archive.File {
		rel, ok := strings.CutPrefix(file.Name, prefix)
		if !ok || file.FileInfo().IsDir() {
			continue
		}
		name, content := strings.CutPrefix(rel, "catalog/")
		if !content && rel != "catalog.version" {
			continue
		}
		if !file.Mode().IsRegular() || file.Mode().Perm()&0111 != 0 || file.UncompressedSize64 > skills.MaxFile ||
			content && (!skills.ValidPath(name) || b.Files[name] != nil || len(b.Files) >= skills.MaxFiles) ||
			!content && (b.Version != "" || file.UncompressedSize64 > 65) {
			return skills.Bundle{}, errors.New("invalid HF skills module entry")
		}
		reader, err := file.Open()
		if err != nil {
			return skills.Bundle{}, err
		}
		data, err := io.ReadAll(io.LimitReader(reader, skills.MaxFile+1))
		reader.Close()
		total += len(data)
		if err != nil || len(data) > skills.MaxFile || total > skills.MaxBytes+64 {
			return skills.Bundle{}, errors.New("invalid or oversized HF skills module")
		}
		if content {
			b.Files[name] = data
		} else {
			b.Version = strings.TrimSpace(string(data))
			if !skills.ValidVersion(b.Version) {
				return skills.Bundle{}, errors.New("invalid HF catalog version")
			}
		}
	}
	return b, skills.ValidateBundle(b)
}

func (r *skillReport) resolve(ctx context.Context, o skillOptions, client *http.Client) (skills.Bundle, error) {
	index, key, token := os.Getenv("HF_SKILLS_INDEX"), os.Getenv("HF_SKILLS_PUBLIC_KEY"), os.Getenv("HF_SKILLS_TOKEN")
	var b skills.Bundle
	var err error
	if index != "" || key != "" || token != "" || o.from != "" {
		public, e := base64.StdEncoding.Strict().DecodeString(key)
		if e != nil || len(public) != ed25519.PublicKeySize || index == "" && !o.offline && o.from == "" {
			return b, errors.New("skills: configure a trusted HF_SKILLS_PUBLIC_KEY (base64 Ed25519) and HF_SKILLS_INDEX for online access")
		}
		src := skills.Source{URL: index, Key: ed25519.PublicKey(public), Client: client, Token: token}
		b, err = r.signed(ctx, o, src)
	} else {
		if o.action == "install" || o.offline {
			r.Source = "bundled"
			b, err = skills.Builtin()
		}
		if err == nil && !o.offline && (o.action == "update" || o.pin != "" && b.Version != o.pin) {
			var version string
			b, version, err = onlineModuleSkills(ctx)
			if err == nil {
				r.Source = bundle.Framework + "@" + version
			}
		}
	}
	if err != nil {
		return skills.Bundle{}, err
	}
	if o.pin != "" && b.Version != o.pin {
		return skills.Bundle{}, fmt.Errorf("skills: version %s unavailable in this source (found %s)", o.pin, b.Version)
	}
	return b, nil
}

func (r *skillReport) signed(ctx context.Context, o skillOptions, src skills.Source) (skills.Bundle, error) {
	var empty skills.Bundle
	root, err := os.UserCacheDir()
	if err != nil {
		return empty, err
	}
	dir := filepath.Join(root, "hf", "skills", fmt.Sprintf("%x", sha256.Sum256(src.Key)))
	floor, cache, err := skills.LatestCache(dir, o.pin)
	if err != nil {
		return empty, err
	}
	if o.from != "" || o.offline {
		file := o.from
		r.Source = "signed file"
		if o.offline {
			r.Source = "signed cache"
			file = cache
			if file == "" {
				r.Source = "bundled"
				return skills.Builtin()
			}
		}
		b, selected, err := src.Read(file, o.pin, floor)
		if err == nil && o.offline && filepath.Base(file) != selected.Hash+"-"+selected.Version {
			return empty, errors.New("skills: cached file does not match the requested release")
		}
		if err == nil && o.from != "" && !o.dryRun {
			err = skills.RememberIndex(dir, selected.Floor)
		}
		return b, err
	}
	r.Source = "signed index"
	selected, err := src.Check(ctx, o.pin, floor)
	if err != nil {
		return empty, err
	}
	r.Notes = selected.Notes
	if o.check {
		return skills.Bundle{Version: selected.Version}, nil
	}
	b, data, err := src.Fetch(ctx, selected)
	if err != nil {
		return empty, err
	}
	if !o.dryRun {
		if err := skills.SaveCache(dir, selected, data); err != nil {
			return empty, err
		}
	}
	return b, nil
}
