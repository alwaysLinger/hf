package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHyperfUpload(t *testing.T) {
	if os.Getenv("M11_PHP") != "1" {
		t.Skip("requires isolated PHP and Hyperf")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("HYPERF_PHP_HOME must be absolute")
	}
	const content = "Order 42 imported\n"
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), filepath.Join(home, "bin", "php"), "testdata/upload.php")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	cmd.Stdin = strings.NewReader(content)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Hyperf: %v %s", err, out)
	}
	var ref struct {
		Present, Missing, Moved, Closed bool
		Size                            int64
		Type, ClientType, Name, Data    string
	}
	if err := json.Unmarshal(out, &ref); err != nil || !ref.Present || !ref.Missing || !ref.Moved || !ref.Closed ||
		ref.Size != int64(len(content)) || ref.Type != "text/plain" || ref.ClientType != "image/png" ||
		ref.Name != "../receipt.png" || ref.Data != content {
		t.Fatalf("unexpected Hyperf observation: %v %s", err, out)
	}
	assertUploadClean(t, dir)

	media, body := uploadBody(t, uploadPart{"file", ref.Name, content})
	body = strings.Replace(body, "Content-Type: text/plain", "Content-Type: "+ref.ClientType, 1)
	var retained UploadedFile
	app := uploadApp(t, UploadLimits{AllowedTypes: []string{"text/plain"}, TempDir: dir}, func(r *http.Request) (Response, error) {
		form, ok := Uploads(r)
		if !ok || len(form.Files["file"]) != 1 || len(form.Files["absent"]) != 0 {
			t.Fatal("file lookup diverged from Hyperf")
		}
		retained = form.Files["file"][0]
		stream, err := retained.Open()
		if err != nil {
			return Response{}, err
		}
		defer stream.Close()
		data, err := io.ReadAll(stream)
		if err != nil || retained.Size != ref.Size || retained.ContentType != ref.Type || string(data) != ref.Data {
			t.Fatalf("metadata or bytes diverged from Hyperf: %v", err)
		}
		return Text(200, "read"), nil
	})
	req := httptest.NewRequest("POST", "/files", strings.NewReader(body))
	req.Header.Set("Content-Type", media)
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if _, err := retained.Open(); w.Code != 200 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Go request cleanup: %d %v", w.Code, err)
	}
	assertUploadClean(t, dir)
	t.Logf("Hyperf and Go agree on presence, missing key, %d bytes, detected %s despite %s, and stream data. PHP CLI moveTo closes access. Go cleans up on handler return.", ref.Size, ref.Type, ref.ClientType)
}
