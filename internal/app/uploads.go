package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/media"
)

// uploadForm is one parsed single-file multipart upload.
type uploadForm struct {
	raw      []byte
	origName string
	fields   map[string]string // small text fields, trimmed
}

// readUpload parses a multipart body holding one "file" part plus the named
// small text fields (each capped at 64 bytes). Unknown parts are drained and
// ignored. On failure it writes the response and returns false.
func (s *Server) readUpload(w http.ResponseWriter, r *http.Request, fields ...string) (*uploadForm, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxUploadBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		badRequest(w, "expected multipart/form-data")
		return nil, false
	}
	tooLarge := func() {
		httpx.Error(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file too large (max %d MB)", s.cfg.MaxUploadBytes>>20))
	}
	f := &uploadForm{fields: map[string]string{}}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				tooLarge()
				return nil, false
			}
			badRequest(w, "malformed upload")
			return nil, false
		}
		name := part.FormName()
		switch {
		case name == "file":
			f.origName = sanitizeFilename(part.FileName())
			f.raw, err = io.ReadAll(io.LimitReader(part, s.cfg.MaxUploadBytes+1))
			if err != nil || int64(len(f.raw)) > s.cfg.MaxUploadBytes {
				tooLarge()
				return nil, false
			}
		case contains(fields, name):
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			f.fields[name] = strings.TrimSpace(string(b))
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<20))
		}
		part.Close()
	}
	if len(f.raw) == 0 {
		httpx.FieldErrors(w, map[string]string{"file": "no file received"})
		return nil, false
	}
	return f, true
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// storedFile is a processed upload written to the uploads folder.
type storedFile struct {
	key      string
	mime     string
	size     int64
	sha256   string
	width    *int64
	height   *int64
	hasThumb int64
}

// storeProcessed writes a media.Process result (and its thumbnail) under a
// fresh random storage key. The caller removes the files with removeFiles
// if the database insert that follows fails.
func (s *Server) storeProcessed(res *media.Result) (*storedFile, error) {
	var kb [16]byte
	if _, err := rand.Read(kb[:]); err != nil {
		return nil, err
	}
	key := hex.EncodeToString(kb[:])
	path, _ := s.filePath(key, false)
	if err := writeFileAtomic(path, res.Data); err != nil {
		return nil, err
	}
	out := &storedFile{key: key, mime: res.Mime, size: int64(len(res.Data))}
	if res.Thumb != nil {
		tp, _ := s.filePath(key, true)
		if err := writeFileAtomic(tp, res.Thumb); err == nil {
			out.hasThumb = 1
		}
	}
	sum := sha256.Sum256(res.Data)
	out.sha256 = hex.EncodeToString(sum[:])
	if res.Width > 0 {
		out.width, out.height = ptrI(int64(res.Width)), ptrI(int64(res.Height))
	}
	return out, nil
}

// serveStoredFile streams an uploaded file with headers that keep it inert:
// exact type, nosniff, a sandboxing CSP, and attachment disposition for PDFs.
func (s *Server) serveStoredFile(w http.ResponseWriter, r *http.Request, key, mimeType string, origName *string,
	thumb bool, cacheControl string, logAttrs ...any) {
	if thumb {
		mimeType = media.MimeJPEG
	}
	path, err := s.filePath(key, thumb)
	if err != nil {
		notFound(w)
		return
	}
	f, err := os.Open(path) // #nosec G304 -- path is built from a validated server-generated key
	if err != nil {
		s.log.Error("open upload", append(logAttrs, "err", err)...)
		notFound(w)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		notFound(w)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mimeType)
	h.Set("X-Content-Type-Options", "nosniff")
	// Uploaded content never runs script, even if opened directly.
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", cacheControl)
	name := "attachment"
	if origName != nil && *origName != "" {
		name = *origName
	}
	disp := "inline"
	if mimeType == media.MimePDF || r.URL.Query().Get("download") == "1" {
		disp = "attachment"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	modTime := st.ModTime()
	if strings.HasPrefix(cacheControl, "no-store") {
		modTime = time.Time{} // no validators either: nothing for a cache to keep
	}
	http.ServeContent(w, r, "", modTime, f)
}

// processUpload runs the media pipeline and maps its errors to a field error.
func (s *Server) processUpload(ctx context.Context, w http.ResponseWriter, raw []byte) (*media.Result, bool) {
	res, err := media.Process(ctx, raw)
	if err != nil {
		httpx.FieldErrors(w, map[string]string{"file": err.Error()})
		return nil, false
	}
	return res, true
}
