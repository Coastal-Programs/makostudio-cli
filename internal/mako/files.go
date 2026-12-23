package mako

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	// Mako Studio cuts off request bodies past this (proxyClientMaxBodySize), which
	// would fail only after the whole file was sent.
	maxUploadBody = 200 << 20
	uploadTimeout = 30 * time.Minute
)

// The first extension of each type names downloads.
var mediaTypes = []struct{ ext, mime string }{
	{".jpg", "image/jpeg"},
	{".jpeg", "image/jpeg"},
	{".png", "image/png"},
	{".webp", "image/webp"},
	{".gif", "image/gif"},
	{".avif", "image/avif"},
	{".heic", "image/heic"},
	{".heif", "image/heif"},
	{".mp4", "video/mp4"},
	{".mov", "video/quicktime"},
	{".webm", "video/webm"},
	{".mp3", "audio/mpeg"},
	{".wav", "audio/wav"},
	{".wav", "audio/x-wav"},
	{".m4a", "audio/mp4"},
	{".aac", "audio/aac"},
	{".ogg", "audio/ogg"},
	{".flac", "audio/flac"},
}

func typeOfFile(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	for _, t := range mediaTypes {
		if t.ext == ext {
			return t.mime
		}
	}
	return ""
}

// MediaKind is image, video or audio, going by the file name, or "" for anything else.
func MediaKind(name string) string {
	kind, _, _ := strings.Cut(typeOfFile(name), "/")
	return kind
}

func extOfType(contentType string) string {
	parsed, _, _ := mime.ParseMediaType(contentType)
	for _, t := range mediaTypes {
		if t.mime == parsed {
			return t.ext
		}
	}
	return ""
}

// CheckUpload says why a local file can't be uploaded, before anything is sent.
func CheckUpload(file string) error {
	info, err := os.Stat(file)
	switch {
	case err != nil:
		return inputErrorf("can't read the file: %w", err)
	case !info.Mode().IsRegular():
		return inputErrorf("%s isn't a file", file)
	case typeOfFile(file) == "":
		return inputErrorf("%s isn't an image, video or audio file that Mako Studio takes", file)
	case info.Size() == 0:
		return inputErrorf("%s is empty", file)
	case info.Size() > maxUploadBody-64<<10: // room for the form around it
		return inputErrorf("%s is too big. Mako Studio takes files up to %d MB", file, maxUploadBody>>20)
	}
	return nil
}

// Upload stores a local file in the library and returns its URL there. It is sent
// once: a second try could store it twice.
func (c *Client) Upload(ctx context.Context, file string) (string, error) {
	if err := CheckUpload(file); err != nil {
		return "", err
	}
	f, err := os.Open(file) //nolint:gosec // G304: the user chose this file
	if err != nil {
		return "", inputErrorf("can't read the file: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", inputErrorf("can't read the file: %w", err)
	}

	// The form is built around the file so it is streamed, not held in memory.
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	// Written by hand like browsers do: Node 22 only reads a quoted name that comes first.
	name := strings.NewReplacer("\\", "%5C", `"`, "%22", "\r", "%0D", "\n", "%0A").Replace(filepath.Base(file))
	_, err = mw.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="files"; filename="` + name + `"`},
		"Content-Type":        {typeOfFile(file)},
	})
	if err != nil {
		return "", fmt.Errorf("building the upload: %w", err)
	}
	head := form.String()
	form.Reset()
	if err = mw.Close(); err != nil {
		return "", fmt.Errorf("building the upload: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	req, err := c.newRequest(ctx, Request{Method: http.MethodPost, Path: "/api/upload"}, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.ContentLength = int64(len(head)) + info.Size() + int64(form.Len())
	req.Body = io.NopCloser(io.MultiReader(strings.NewReader(head), io.LimitReader(f, info.Size()), &form))

	var out struct {
		URLs   []string `json:"urls"`
		Failed []string `json:"failed"`
	}
	if err := c.send(req, &out); err != nil {
		return "", err
	}
	if len(out.URLs) != 1 {
		return "", inputErrorf("Mako Studio couldn't process %s", filepath.Base(file)) //nolint:staticcheck,revive // product name
	}
	return out.URLs[0], nil
}

// Saved is a downloaded file.
type Saved struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// Download saves an asset's original in dir. The file only appears once it is
// complete, and an existing one is kept unless overwrite is set.
func (c *Client) Download(ctx context.Context, ref AssetRef, dir string, overwrite bool) (saved Saved, err error) {
	resp, err := c.Open(ctx, ref.Path())
	if err != nil {
		return Saved{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	name := path.Base(ref.URL)
	if ref.Type != "file" {
		name = ref.Type + "-" + ref.ID + extOfType(resp.Header.Get("Content-Type"))
	}
	target := filepath.Join(dir, name)
	free := func() error {
		if _, statErr := os.Lstat(target); overwrite || errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		return inputErrorf("%s already exists. Use --force to replace it", target)
	}
	if err = free(); err != nil {
		return Saved{}, err
	}
	tmp, err := os.CreateTemp(dir, ".mako-*.part")
	if err != nil {
		return Saved{}, fmt.Errorf("saving the file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	n, err := io.Copy(tmp, resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return Saved{}, ctx.Err()
		}
		return Saved{}, fmt.Errorf("the download stopped early: %w", networkError(err))
	}
	if err = tmp.Chmod(0o644); err != nil {
		return Saved{}, fmt.Errorf("saving the file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return Saved{}, fmt.Errorf("saving the file: %w", err)
	}
	if err = free(); err != nil {
		return Saved{}, err
	}
	if err = os.Rename(tmp.Name(), target); err != nil {
		return Saved{}, fmt.Errorf("saving the file: %w", err)
	}
	return Saved{Path: target, Bytes: n}, nil
}
