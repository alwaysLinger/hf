// Command skillpack signs the checked-out HF skills catalog entirely offline.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hyperf/hf/src/internal/skills"
)

const usage = `skillpack --out NEW_DIR --sequence N --expires RFC3339 [--notes TEXT]
Read one base64-encoded Ed25519 seed (32 bytes) from stdin until EOF.
Sign the embedded catalog for local distribution. No upload is performed.
Use a new positive sequence for every index, even when only renewing expiry.
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "skillpack", err)
		os.Exit(1)
	}
}

func readKey(in io.Reader) (ed25519.PrivateKey, error) {
	invalid := errors.New("expected a single base64 Ed25519 seed on stdin")
	encoding := base64.StdEncoding.Strict()
	width := encoding.EncodedLen(ed25519.SeedSize)
	data, err := io.ReadAll(io.LimitReader(in, int64(width+3)))
	defer clear(data)
	if err != nil {
		return nil, invalid
	}
	if trimmed, newline := bytes.CutSuffix(data, []byte("\n")); newline {
		data = bytes.TrimSuffix(trimmed, []byte("\r"))
	}
	if len(data) != width {
		return nil, invalid
	}
	seed := make([]byte, encoding.DecodedLen(width))
	defer clear(seed)
	n, err := encoding.Decode(seed, data)
	if err != nil || n != ed25519.SeedSize {
		return nil, invalid
	}
	return ed25519.NewKeyFromSeed(seed[:n]), nil
}

func run(args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("skillpack", flag.ContinueOnError)
	// Never echo mistyped secrets, unknown options or positional arguments.
	flags.SetOutput(io.Discard)
	dir := flags.String("out", "", "new output directory")
	seq := flags.Uint64("sequence", 0, "monotonic index sequence")
	until := flags.String("expires", "", "index expiry")
	notes := flags.String("notes", "", "release notes")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(out, usage)
		return err
	}
	if err != nil || flags.NArg() != 0 || *dir == "" || *seq == 0 {
		return errors.New("specify --out, --sequence and --expires. See --help")
	}
	expires, err := time.Parse(time.RFC3339, *until)
	if err != nil || !time.Now().Before(expires) {
		return errors.New("--expires must be a future RFC3339 timestamp")
	}

	b, err := skills.Builtin()
	if err != nil {
		return err
	}
	archive, err := skills.BuildArchive(b)
	if err != nil {
		return err
	}
	key, err := readKey(in)
	if err != nil {
		return err
	}
	defer clear(key)
	pub := key.Public().(ed25519.PublicKey)
	release := skills.Release{
		Version: b.Version, MinProtocol: skills.Protocol, MaxProtocol: skills.Protocol,
		SHA256: fmt.Sprintf("%x", sha256.Sum256(archive)), Size: int64(len(archive)), Notes: *notes,
	}
	index, err := skills.SignIndex(skills.Index{
		Format: skills.IndexFormat, Sequence: *seq, Expires: expires.UTC(), Releases: []skills.Release{release},
	}, key)
	if err != nil {
		return err
	}
	offline, err := skills.Offline(index, b.Version, archive)
	if err != nil {
		return err
	}
	source := skills.Source{Key: pub}
	if _, _, err := source.Open(offline, b.Version, skills.Floor{}); err != nil {
		return err
	}
	base := "hf-skills-" + b.Version
	return writeNew(*dir, []asset{
		{"public-key.txt", []byte(base64.StdEncoding.EncodeToString(pub) + "\n")},
		{base + ".zip", archive},
		{base + ".hfskills", offline},
		{"index.json", index},
	})
}

type asset struct {
	name string
	data []byte
}

// Write the index last. Clean up only the files we created on failure.
func writeNew(dir string, assets []asset) error {
	dir = filepath.Clean(dir)
	parent, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return errors.New("expected an existing parent for --out")
	}
	defer parent.Close()
	name := filepath.Base(dir)
	if err := parent.Mkdir(name, 0700); err != nil {
		return errors.New("--out must be a new, writable directory")
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		parent.Remove(name)
		return errors.New("cannot open new output directory")
	}
	created := 0
	complete := false
	defer func() {
		if !complete {
			for _, item := range assets[:created] {
				root.Remove(item.name)
			}
		}
		root.Close()
		if !complete {
			parent.Remove(name)
		}
	}()
	for _, item := range assets {
		f, err := root.OpenFile(item.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		created++
		_, err = f.Write(item.data)
		if err == nil {
			err = f.Sync()
		}
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	complete = true
	return nil
}
