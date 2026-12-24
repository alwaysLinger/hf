package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/huangdijia/hyperf-go/src/event"
)

type uploadPart struct{ name, filename, value string }

func uploadBody(t *testing.T, parts ...uploadPart) (string, string) {
	t.Helper()
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	for _, p := range parts {
		if p.filename == "" {
			if err := writer.WriteField(p.name, p.value); err != nil {
				t.Fatal(err)
			}
			continue
		}
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", multipart.FileContentDisposition(p.name, p.filename))
		hdr.Set("Content-Type", "text/plain")
		file, err := writer.CreatePart(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, p.value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return writer.FormDataContentType(), b.String()
}

func uploadApp(t *testing.T, limits UploadLimits, handle Handler) *App {
	t.Helper()
	mw, err := Upload(limits)
	if err != nil {
		t.Fatal(err)
	}
	return mustServer(t, Options{
		Events: event.New(), MaxJSONBytes: 1, Exceptions: ExceptionChain{JSONExceptions(nil)},
		Routes: []Route{{"POST", "/files", handle, []Middleware{mw}}},
	})
}

func postUpload(t *testing.T, s *httptest.Server, media, data string, stream bool, want int) string {
	t.Helper()
	var body io.Reader = strings.NewReader(data)
	if stream {
		body = struct{ io.Reader }{body} // no Content-Length
	}
	resp, err := s.Client().Post(s.URL+"/files?tag=ignore", media, body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("got %d %q %v, want %d", resp.StatusCode, got, err, want)
	}
	return string(got)
}

func assertUploadClean(t *testing.T, dir string) {
	t.Helper()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("temporary directory %v: %v", files, err)
	}
}

func TestUploadHTTP(t *testing.T) {
	dir := t.TempDir()
	media, body := uploadBody(t,
		uploadPart{"tag", "", "red"}, uploadPart{"file", "../../escape.txt", "one"},
		uploadPart{"tag", "", "blue"}, uploadPart{"file", "C:\\escape.txt", "four"})
	limits := UploadLimits{
		MaxBytes: int64(len(body)), MaxFileBytes: 4, MaxFieldBytes: 4, MaxFiles: 2, MaxFields: 2,
		TempDir: dir, AllowedTypes: []string{"Text/Plain"},
	}
	s := httptest.NewServer(uploadApp(t, limits, func(r *http.Request) (Response, error) {
		form, ok := Uploads(r)
		if !ok || len(form.Files["file"]) != 2 || !slices.Equal(form.Values["tag"], []string{"red", "blue"}) {
			return Response{}, errors.New("lost or merged fields")
		}
		var values []string
		for _, item := range form.Files["file"] {
			if item.ContentType != "text/plain" || filepath.Dir(filepath.Dir(item.file.Name())) != dir ||
				strings.Contains(filepath.Base(item.file.Name()), "escape") {
				return Response{}, errors.New("incorrect file metadata")
			}
			for range 2 {
				rc, err := item.Open()
				if err != nil {
					return Response{}, err
				}
				data, err := io.ReadAll(rc)
				if rc.Close() != nil || err != nil || int64(len(data)) != item.Size {
					return Response{}, errors.New("read failed")
				}
				values = append(values, string(data))
			}
		}
		return Text(201, strings.Join(values, ",")), nil
	}))
	defer s.Close()
	limits.AllowedTypes[0] = "image/png"
	for _, stream := range []bool{false, true} {
		if got := postUpload(t, s, media, body, stream, 201); got != "one,one,four,four" {
			t.Fatal(got)
		}
		assertUploadClean(t, dir)
	}
}

func TestUploadFailures(t *testing.T) {
	dir := t.TempDir()
	file := uploadPart{"file", "f.txt", "hello"}
	field := uploadPart{"key", "", "label"}
	media, body := uploadBody(t, file)
	limits := UploadLimits{
		MaxBytes: 2048, MaxFileBytes: 5, MaxFieldBytes: 5, MaxFiles: 1, MaxFields: 1,
		TempDir: dir, AllowedTypes: []string{"text/plain"},
	}
	s := httptest.NewServer(uploadApp(t, limits, func(*http.Request) (Response, error) {
		t.Error("rejected upload reached endpoint")
		return Text(200, ""), nil
	}))
	defer s.Close()
	for _, tc := range []struct {
		name  string
		parts []uploadPart
		code  int
	}{
		{"file-size", []uploadPart{{"file", "f", "123456"}}, 413},
		{"field-size", []uploadPart{file, {"key", "", "123456"}}, 413},
		{"file-count", []uploadPart{file, file}, 413},
		{"field-count", []uploadPart{file, field, field}, 413},
		{"sniff-type", []uploadPart{{"file", "note.txt", "\x00bin"}}, 415},
		{"unnamed", []uploadPart{{"", "f", "hi"}}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			typ, data := uploadBody(t, tc.parts...)
			postUpload(t, s, typ, data, true, tc.code)
			assertUploadClean(t, dir)
		})
	}
	for _, tc := range []struct {
		name, typ, data string
		stream          bool
		code            int
	}{
		{"not-multipart", "text/plain", "abc", false, 415},
		{"boundary", "multipart/form-data", body, true, 400},
		{"empty", media, "", false, 400},
		{"truncated", media, body[:len(body)-25], false, 400},
		{"no-file-selected", media, strings.Replace(body, "f.txt", "", 1), true, 400},
		{"transfer-encoding", media, strings.Replace(body, "Content-Type:", "Content-Transfer-Encoding: base64\r\nContent-Type:", 1), true, 400},
		{"declared-total", media, body + strings.Repeat("x", 2048), false, 413},
		{"streamed-epilogue", media, body + strings.Repeat("x", 2048), true, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			postUpload(t, s, tc.typ, tc.data, tc.stream, tc.code)
			assertUploadClean(t, dir)
		})
	}
}

func TestUploadCleanup(t *testing.T) {
	dir := t.TempDir()
	media, body := uploadBody(t, uploadPart{"file", "x", "hello"})
	for _, mode := range []string{"success", "error", "panic"} {
		t.Run(mode, func(t *testing.T) {
			var retained UploadedFile
			var reader io.ReadCloser
			app := uploadApp(t, UploadLimits{TempDir: dir, AllowedTypes: []string{"text/plain"}}, func(r *http.Request) (Response, error) {
				form, _ := Uploads(r)
				retained = form.Files["file"][0]
				delete(form.Files, "file")
				var err error
				reader, err = retained.Open()
				if err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "error":
					return Response{}, errors.New("endpoint failed")
				case "panic":
					panic("endpoint failed")
				}
				return Text(201, ""), nil
			})
			req := httptest.NewRequest("POST", "/files", strings.NewReader(body))
			req.Header.Set("Content-Type", media)
			w := httptest.NewRecorder()
			app.ServeHTTP(w, req)
			if mode == "success" && w.Code != 201 || mode != "success" && w.Code != 500 {
				t.Fatal(w.Code)
			}
			if _, err := retained.Open(); !errors.Is(err, os.ErrClosed) {
				t.Fatal("file reopened after handler returned")
			}
			if _, err := io.ReadAll(reader); err == nil {
				t.Fatal("reader outlived its batch")
			}
			reader.Close()
			assertUploadClean(t, dir)
		})
	}
}

type uploadCancelBody struct {
	io.Reader
	cancel func()
}

func (b uploadCancelBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.cancel()
	return n, err
}

func TestUploadCancellation(t *testing.T) {
	dir := t.TempDir()
	media, data := uploadBody(t, uploadPart{"file", "x", strings.Repeat("x", 1<<16)})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := uploadApp(t, UploadLimits{TempDir: dir, AllowedTypes: []string{"text/plain"}}, func(*http.Request) (Response, error) {
		t.Fatal("cancelled request reached endpoint")
		return Response{}, nil
	})
	observed := false
	req := httptest.NewRequestWithContext(ctx, "POST", "/files", uploadCancelBody{strings.NewReader(data), func() {
		if files, _ := filepath.Glob(filepath.Join(dir, "*", "*")); len(files) != 0 {
			observed = true
			cancel()
		}
	}})
	req.Header.Set("Content-Type", media)
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != 408 || !observed {
		t.Fatalf("got %d, cancelled mid-file: %v", w.Code, observed)
	}
	assertUploadClean(t, dir)
}

func TestUploadIsolation(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { assertUploadClean(t, dir) })
	s := httptest.NewServer(uploadApp(t, UploadLimits{TempDir: dir, AllowedTypes: []string{"text/plain"}}, func(r *http.Request) (Response, error) {
		form, _ := Uploads(r)
		file := form.Files["file"][0]
		reader, err := file.Open()
		if err != nil {
			return Response{}, err
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
		return Text(201, string(data)), err
	}))
	t.Cleanup(s.Close)
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			value := fmt.Sprintf("%d-%s", i, strings.Repeat("x", 1<<15))
			media, data := uploadBody(t, uploadPart{"file", "same.txt", value})
			if got := postUpload(t, s, media, data, true, 201); got != value {
				t.Fatal("file contents crossed requests")
			}
		})
	}
}

func TestUploadConfiguration(t *testing.T) {
	for _, limits := range []UploadLimits{
		{}, {AllowedTypes: []string{"text/*"}}, {AllowedTypes: []string{"text/plain; charset=utf-8"}},
		{AllowedTypes: []string{"image/png"}, MaxFiles: -1},
		{AllowedTypes: []string{"image/png"}, MaxBytes: -1},
	} {
		if _, err := Upload(limits); err == nil {
			t.Errorf("accepted invalid limits: %+v", limits)
		}
	}
	if _, ok := Uploads(httptest.NewRequest("GET", "/", nil)); ok {
		t.Fatal("form outside middleware")
	}
	if _, err := (UploadedFile{}).Open(); !errors.Is(err, os.ErrInvalid) {
		t.Fatal("zero file readable")
	}
	dir := t.TempDir()
	s := httptest.NewServer(uploadApp(t, UploadLimits{
		TempDir: filepath.Join(dir, "absent"), AllowedTypes: []string{"text/plain"},
	}, defaultText))
	defer s.Close()
	media, body := uploadBody(t, uploadPart{"file", "x", "hello"})
	if got := postUpload(t, s, media, body, false, 500); strings.Contains(got, dir) {
		t.Fatal("temporary path exposed")
	}
}
