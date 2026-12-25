package web

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// UploadLimits bounds a single multipart request. Zero limits default to
// 8 MiB total, 4 MiB per file, 64 KiB per field, 4 files and 32 fields.
// AllowedTypes is required. TempDir defaults to the system temporary directory.
type UploadLimits struct {
	MaxBytes, MaxFileBytes, MaxFieldBytes int64
	MaxFiles, MaxFields                   int
	AllowedTypes                          []string
	TempDir                               string
}

// UploadForm keeps each occurrence in arrival order within its key.
type UploadForm struct {
	Values url.Values
	Files  map[string][]UploadedFile
}

// UploadedFile exposes only observed metadata, never a client-supplied path.
type UploadedFile struct {
	Size        int64
	ContentType string
	file        *os.File
}

// Open returns an independent reader valid only during the middleware call.
func (f UploadedFile) Open() (io.ReadCloser, error) {
	if f.file == nil {
		return nil, os.ErrInvalid
	}
	info, err := f.file.Stat()
	if err != nil {
		return nil, os.ErrClosed
	}
	return io.NopCloser(io.NewSectionReader(f.file, 0, info.Size())), nil
}

type uploadKey struct{}

// Uploads returns the form parsed by Upload, without merging query parameters.
func Uploads(r *http.Request) (*UploadForm, bool) {
	form, ok := r.Context().Value(uploadKey{}).(*UploadForm)
	return form, ok
}

// Upload builds a multipart/form-data middleware. Attach it after access
// checks. Handlers must validate required keys and consume files synchronously.
func Upload(limits UploadLimits) (Middleware, error) {
	return uploadWithCopy(limits, io.Copy)
}

func uploadWithCopy(limits UploadLimits, copyPart func(io.Writer, io.Reader) (int64, error)) (Middleware, error) {
	if limits.MaxBytes < 0 || limits.MaxFileBytes < 0 || limits.MaxFieldBytes < 0 ||
		limits.MaxFiles < 0 || limits.MaxFields < 0 || len(limits.AllowedTypes) == 0 {
		return nil, errors.New("web: invalid upload limits or missing allowed types")
	}
	if limits.MaxBytes == 0 {
		limits.MaxBytes = 8 << 20
	}
	if limits.MaxFileBytes == 0 {
		limits.MaxFileBytes = 4 << 20
	}
	if limits.MaxFieldBytes == 0 {
		limits.MaxFieldBytes = 64 << 10
	}
	if limits.MaxFiles == 0 {
		limits.MaxFiles = 4
	}
	if limits.MaxFields == 0 {
		limits.MaxFields = 32
	}
	allowed := make(map[string]bool, len(limits.AllowedTypes))
	for _, value := range limits.AllowedTypes {
		typ, params, err := mime.ParseMediaType(value)
		if err != nil || !strings.Contains(typ, "/") || strings.Contains(typ, "*") || len(params) != 0 {
			return nil, errors.New("web: expected an exact upload media type")
		}
		allowed[typ] = true
	}
	return func(next Handler) Handler {
		return func(r *http.Request) (res Response, err error) {
			if err = r.Context().Err(); err != nil {
				return Response{}, err
			}
			typ, params, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if len(r.Header.Values("Content-Type")) != 1 || typ != "multipart/form-data" {
				return Response{}, &HTTPError{415, "expected multipart/form-data"}
			}
			boundary := params["boundary"]
			if parseErr != nil || boundary == "" || len(boundary) > 70 || r.Body == nil {
				return Response{}, &HTTPError{400, "invalid multipart body"}
			}
			if r.ContentLength > limits.MaxBytes {
				return Response{}, &HTTPError{413, "upload too large"}
			}
			dir, err := os.MkdirTemp(limits.TempDir, "hf-upload-")
			if err != nil {
				return Response{}, err
			}
			batch := uploadBatch{dir: dir, copyPart: copyPart}
			defer func() {
				if closeErr := batch.close(); closeErr != nil {
					res, err = Response{}, closeErr
				}
			}()
			body := http.MaxBytesReader(nil, r.Body, limits.MaxBytes)
			form, err := batch.parse(multipart.NewReader(uploadReader{r.Context(), body}, boundary), limits, allowed)
			if err == nil {
				// The closing boundary can precede an over-limit epilogue,
				// even when the client sent no Content-Length.
				_, err = io.Copy(io.Discard, uploadReader{r.Context(), body})
			}
			if cause := r.Context().Err(); cause != nil {
				return Response{}, cause
			}
			if err != nil {
				var oversized *http.MaxBytesError
				var failure *HTTPError
				var disk *os.PathError
				switch {
				case errors.As(err, &oversized), errors.Is(err, multipart.ErrMessageTooLarge):
					return Response{}, &HTTPError{413, "upload too large"}
				case errors.As(err, &failure), errors.As(err, &disk):
					return Response{}, err
				default:
					return Response{}, &HTTPError{400, "invalid multipart body"}
				}
			}
			return next(r.WithContext(context.WithValue(r.Context(), uploadKey{}, form)))
		}
	}, nil
}

type uploadReader struct {
	ctx context.Context
	src io.Reader
}

func (r uploadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// Keep cleanup independent of any changes a handler makes to UploadForm.
type uploadBatch struct {
	dir      string
	files    []*os.File
	copyPart func(io.Writer, io.Reader) (int64, error)
}

func (b *uploadBatch) close() (err error) {
	for _, f := range b.files {
		err = errors.Join(err, f.Close())
	}
	return errors.Join(err, os.RemoveAll(b.dir))
}

func (b *uploadBatch) parse(reader *multipart.Reader, limits UploadLimits, allowed map[string]bool) (*UploadForm, error) {
	form := &UploadForm{Values: url.Values{}, Files: map[string][]UploadedFile{}}
	fields := 0
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return form, nil
		}
		if err != nil {
			return nil, err
		}
		kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		key := params["name"]
		if err != nil || kind != "form-data" || key == "" || len(part.Header.Values("Content-Disposition")) != 1 ||
			len(part.Header.Values("Content-Transfer-Encoding")) != 0 {
			return nil, &HTTPError{400, "invalid multipart headers"}
		}
		if filename, ok := params["filename"]; ok {
			if filename == "" {
				return nil, &HTTPError{400, "empty upload filename"}
			}
			if len(b.files) >= limits.MaxFiles {
				return nil, &HTTPError{413, "too many files"}
			}
			file, err := b.save(io.LimitReader(part, limits.MaxFileBytes), allowed)
			if err != nil {
				return nil, err
			}
			form.Files[key] = append(form.Files[key], file)
		} else {
			fields++
			if fields > limits.MaxFields {
				return nil, &HTTPError{413, "too many fields"}
			}
			data, err := io.ReadAll(io.LimitReader(part, limits.MaxFieldBytes))
			if err != nil {
				return nil, err
			}
			form.Values.Add(key, string(data))
		}
		// Distinguish exact-size parts from overflow without ever writing
		// an extra byte to the temporary file.
		if n, err := io.CopyN(io.Discard, part, 1); n > 0 {
			return nil, &HTTPError{413, "multipart part too large"}
		} else if err != io.EOF {
			return nil, err
		}
	}
}

func (b *uploadBatch) save(src io.Reader, allowed map[string]bool) (UploadedFile, error) {
	prefix, err := io.ReadAll(io.LimitReader(src, 512))
	if err != nil {
		return UploadedFile{}, err
	}
	typ, _, err := mime.ParseMediaType(http.DetectContentType(prefix))
	if err != nil || !allowed[typ] {
		return UploadedFile{}, &HTTPError{415, "unsupported upload type"}
	}
	f, err := os.CreateTemp(b.dir, "part-")
	if err != nil {
		return UploadedFile{}, err
	}
	b.files = append(b.files, f)
	n, err := b.copyPart(f, io.MultiReader(bytes.NewReader(prefix), src))
	if err != nil {
		return UploadedFile{}, err
	}
	return UploadedFile{Size: n, ContentType: typ, file: f}, nil
}
