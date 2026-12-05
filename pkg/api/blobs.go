package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// blobURLTTL is how long a signed evidence URL works. URLs are minted whenever a proof is
// read, so the web UI and agents always get fresh ones.
const blobURLTTL = 15 * time.Minute

func (s *Server) blobSig(id uuid.UUID, exp int64) string {
	m := hmac.New(sha256.New, s.o.SigningKey)
	m.Write([]byte("blob:" + id.String() + ":" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) signBlobURL(origin string, id uuid.UUID, exp time.Time) string {
	e := exp.Unix()
	return origin + "/blobs/" + id.String() + "?exp=" + strconv.FormatInt(e, 10) + "&sig=" + s.blobSig(id, e)
}

// inlineTypes may be shown in the browser; everything else downloads as an attachment so
// uploaded HTML or SVG never runs on Prova's origin.
var inlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/avif": true,
	"video/mp4": true, "video/webm": true, "video/quicktime": true,
	"text/plain": true, "application/json": true, "application/pdf": true,
}

// serveBlob streams an evidence object with HTTP range support (video seeking).
func (s *Server) serveBlob(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	q := r.URL.Query()
	exp, _ := strconv.ParseInt(q.Get("exp"), 10, 64)
	if err != nil || exp < time.Now().Unix() || !hmac.Equal([]byte(q.Get("sig")), []byte(s.blobSig(id, exp))) {
		http.Error(w, "link expired or invalid; reopen the proof to get a fresh link", http.StatusForbidden)
		return
	}
	e, err := s.st.GetEvidenceByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (e.StorageKey == "" || e.State != "ready")) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	info, err := s.o.Blob.Stat(r.Context(), e.StorageKey)
	if errors.Is(err, blob.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	mt, _, _ := mime.ParseMediaType(e.ContentType)
	ct := e.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	disp := "inline"
	if !inlineTypes[mt] {
		disp, ct = "attachment", "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": downloadName(e)}))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=900")
	if e.SHA256 != "" {
		h.Set("ETag", `"`+e.SHA256+`"`)
	}
	rs := &objectReader{ctx: r, st: s.o.Blob, key: e.StorageKey, size: info.Size}
	defer rs.Close()
	http.ServeContent(w, r, "", e.CreatedAt, rs)
}

var preferredExt = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "video/mp4": ".mp4",
	"video/webm": ".webm", "video/quicktime": ".mov", "text/plain": ".txt", "application/json": ".json", "application/pdf": ".pdf",
}

func downloadName(e store.Evidence) string {
	name := e.ID.String()
	mt, _, _ := mime.ParseMediaType(e.ContentType)
	if ext, ok := preferredExt[mt]; ok {
		return name + ext
	}
	if exts, _ := mime.ExtensionsByType(e.ContentType); len(exts) > 0 {
		name += exts[0]
	}
	return name
}

// objectReader is an io.ReadSeeker over a blob.Store object for http.ServeContent. It
// opens a ranged read at the current offset on the first Read after a Seek.
type objectReader struct {
	ctx  *http.Request
	st   blob.Store
	key  string
	size int64
	pos  int64
	rc   io.ReadCloser
}

func (o *objectReader) Read(p []byte) (int, error) {
	if o.pos >= o.size {
		return 0, io.EOF
	}
	if o.rc == nil {
		rc, err := o.st.Open(o.ctx.Context(), o.key, o.pos, -1)
		if err != nil {
			return 0, err
		}
		o.rc = rc
	}
	n, err := o.rc.Read(p)
	o.pos += int64(n)
	return n, err
}

func (o *objectReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = o.pos + offset
	case io.SeekEnd:
		abs = o.size + offset
	}
	if abs < 0 {
		return 0, errors.New("negative position")
	}
	if abs != o.pos {
		o.Close()
		o.pos = abs
	}
	return abs, nil
}

func (o *objectReader) Close() error {
	if o.rc != nil {
		err := o.rc.Close()
		o.rc = nil
		return err
	}
	return nil
}
