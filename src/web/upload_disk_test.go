package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/hyperf/hyperf-go/src/di"
	"github.com/hyperf/hyperf-go/src/event"
)

func TestM36UploadDiskFull(t *testing.T) {
	tmpfs := os.Getenv("M36_UPLOAD_TMPFS")
	dir, err := os.MkdirTemp(tmpfs, "m36-disk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var files []*os.File
	// Fail part two only once, after writing a real prefix. Keep both
	// descriptors so unlinking a still-open file cannot pass the test.
	copyPart := func(dst io.Writer, src io.Reader) (int64, error) {
		f := dst.(*os.File)
		files = append(files, f)
		if len(files) != 2 {
			return io.Copy(f, src)
		}
		n, err := io.CopyN(f, src, 3)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "linux" {
			full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer full.Close()
			_, err = io.Copy(full, src)
			if !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("/dev/full: %v", err)
			}
			t.Log("kernel ENOSPC from /dev/full after partial upload")
			return n, err
		}
		t.Log("simulated ENOSPC after partial upload")
		return n, &os.PathError{Op: "write", Path: f.Name(), Err: syscall.ENOSPC}
	}
	limits := UploadLimits{TempDir: dir, AllowedTypes: []string{"text/plain"}}
	var upload Middleware
	second := "second"
	if tmpfs != "" {
		// On an isolated 64 KiB mount, exercise the public middleware with
		// no injected failure and a larger second part.
		upload, err = Upload(limits)
		second = strings.Repeat("b", 256<<10)
	} else {
		upload, err = uploadWithCopy(limits, copyPart)
	}
	if err != nil {
		t.Fatal(err)
	}
	var trace []string
	resource := di.NewScoped(func(context.Context) (bool, func() error, error) {
		return true, func() error {
			trace = append(trace, "release")
			return nil
		}, nil
	})
	d := event.New()
	if err := d.On(Received, 0, func(ctx context.Context, _ any) error {
		_, err := resource.Get(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var final error
	if err := d.On(Terminated, 0, func(_ context.Context, p any) error {
		trace = append(trace, Terminated)
		final = p.(*RequestEvent).Err
		assertUploadClean(t, dir)
		for _, f := range files {
			if _, err := f.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("temporary upload not closed: %v", err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	handle := func(r *http.Request) (Response, error) {
		trace = append(trace, "business")
		form, ok := Uploads(r)
		if !ok || len(form.Files["file"]) != 2 || form.Files["file"][1].Size != 6 {
			t.Error("incomplete upload reached business handler")
		}
		return Text(201, "created"), nil
	}
	app := mustServer(t, Options{
		Events: d, MaxJSONBytes: 256, Exceptions: ExceptionChain{JSONExceptions(nil)},
		Routes: []Route{{"POST", "/files", handle, []Middleware{upload}}},
	})
	post := func(data string, status int, response string, want ...string) {
		t.Helper()
		media, body := uploadBody(t, uploadPart{"file", "a.txt", "first"}, uploadPart{"file", "b.txt", data})
		trace = nil
		r := httptest.NewRequest("POST", "/files", strings.NewReader(body))
		r.Header.Set("Content-Type", media)
		w := &countingRecorder{ResponseRecorder: httptest.NewRecorder()}
		app.ServeHTTP(w, r)
		if w.headers != 1 || w.writes != 1 || w.Code != status || w.Body.String() != response {
			t.Fatalf("headers=%d writes=%d status=%d body=%q", w.headers, w.writes, w.Code, w.Body)
		}
		if !slices.Equal(trace, want) {
			t.Fatalf("trace=%v want=%v", trace, want)
		}
	}
	post(second, 500, `{"status":500,"message":"Internal Server Error"}`, Terminated, "release")
	var disk *os.PathError
	if !errors.As(final, &disk) || disk.Op != "write" || !errors.Is(disk, syscall.ENOSPC) || (tmpfs == "" && len(files) != 2) {
		t.Fatalf("files=%d error=%v", len(files), final)
	}
	if tmpfs != "" {
		t.Log("kernel ENOSPC writing to isolated upload directory")
	}
	post("second", 201, "created", "business", Terminated, "release")
	if final != nil || (tmpfs == "" && len(files) != 4) {
		t.Fatalf("retry files=%d error=%v", len(files), final)
	}
}
