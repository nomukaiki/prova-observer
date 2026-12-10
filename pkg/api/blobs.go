package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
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

// embedTypes may be embedded in pull request descriptions: images GitHub shows inline
// and videos it links to.
var embedTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"video/mp4": true, "video/webm": true, "video/quicktime": true,
}

// embeddable reports whether e may get an embed URL: a ready screenshot or video whose
// only data is synthetic. Possibly sensitive evidence stays behind sign-in (ADR 0016).
func (s *Server) embeddable(e store.Evidence) bool {
	mt, _, _ := mime.ParseMediaType(e.ContentType)
	return !s.o.NoEmbeds && e.State == "ready" && e.StorageKey != "" && e.DataSource == "synthetic" &&
		(e.Kind == "screenshot" || e.Kind == "video") && embedTypes[mt]
}

func (s *Server) embedSig(id uuid.UUID) string {
	m := hmac.New(sha256.New, s.o.SigningKey)
	m.Write([]byte("embed:" + id.String()))
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// embedURL is a long-lived link to e. The file extension lets Markdown renderers and
// browsers tell images from videos; the server ignores it.
func (s *Server) embedURL(origin string, e store.Evidence) string {
	return origin + "/embed/" + e.ID.String() + "/" + s.embedSig(e.ID) + path.Ext(downloadName(e))
}

// serveEmbed serves an embed URL. It works until the evidence is deleted, for anyone who
// has the link (GitHub fetches images through its camo proxy, without credentials).
func (s *Server) serveEmbed(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	sig := strings.TrimSuffix(r.PathValue("file"), path.Ext(r.PathValue("file")))
	if err != nil || s.o.NoEmbeds || !hmac.Equal([]byte(sig), []byte(s.embedSig(id))) {
		http.NotFound(w, r)
		return
	}
	e, err := s.st.GetEvidenceByID(r.Context(), id)
	if err == nil {
		// Serve a team's evidence only on its own origin (prova-cloud: its subdomain).
		if org, oerr := s.o.ResolveOrganization(r); oerr != nil || org != e.OrgID {
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) || (err == nil && !s.embeddable(e)) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	s.serveEvidence(w, r, e, "public, max-age=3600")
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
	s.serveEvidence(w, r, e, "private, max-age=900")
}

func (s *Server) serveEvidence(w http.ResponseWriter, r *http.Request, e store.Evidence, cacheControl string) {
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
	h.Set("Cache-Control", cacheControl)
	h.Set("X-Content-Type-Options", "nosniff")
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
