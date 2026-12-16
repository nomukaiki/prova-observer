package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// tus implements the tus 1.0 core protocol (HEAD, PATCH, OPTIONS) for uploads created by
// CreateUpload. Each PATCH is stored as one part, written whole or not at all, so a
// client that loses its connection asks HEAD for the offset and sends the rest again.
// Requests authenticate with the upload token: Authorization: Bearer prova_upl_...
func (s *Server) tus(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Tus-Resumable", "1.0.0")
	h.Set("Cache-Control", "no-store")
	if r.Method == http.MethodOptions {
		h.Set("Tus-Version", "1.0.0")
		h.Set("Tus-Max-Size", strconv.FormatInt(s.o.Limits.MaxUploadBytes, 10))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Header.Get("Tus-Resumable") != "1.0.0" {
		h.Set("Tus-Version", "1.0.0")
		http.Error(w, "Tus-Resumable: 1.0.0 is required", http.StatusPreconditionFailed)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	_, secret, err := tokens.Parse(tokens.Upload, tokens.FromAuthorization(r.Header.Get("Authorization")))
	if err != nil {
		http.Error(w, "upload token required", http.StatusUnauthorized)
		return
	}
	u, err := s.st.UploadForToken(r.Context(), id, tokens.Hash(secret))
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "upload not found or expired", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodHead:
		h.Set("Upload-Offset", strconv.FormatInt(u.Offset, 10))
		h.Set("Upload-Length", strconv.FormatInt(u.Total, 10))
		w.WriteHeader(http.StatusOK)
	case http.MethodPatch:
		s.tusPatch(w, r, u)
	default:
		h.Set("Allow", "OPTIONS, HEAD, PATCH")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) tusPatch(w http.ResponseWriter, r *http.Request, u store.Upload) {
	ctx := r.Context()
	if r.Header.Get("Content-Type") != "application/offset+octet-stream" {
		http.Error(w, "Content-Type must be application/offset+octet-stream", http.StatusUnsupportedMediaType)
		return
	}
	offset, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil {
		http.Error(w, "Upload-Offset is required", http.StatusBadRequest)
		return
	}
	tx, u, err := s.st.LockUpload(ctx, u.ID)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if u.CompletedAt != nil || offset != u.Offset {
		w.Header().Set("Upload-Offset", strconv.FormatInt(u.Offset, 10))
		http.Error(w, "Upload-Offset does not match; send HEAD for the current offset", http.StatusConflict)
		return
	}
	remaining := min(u.Total-u.Offset, s.o.Limits.MaxPartBytes)
	if r.ContentLength > remaining {
		http.Error(w, "request body is larger than the rest of the upload or the part limit ("+strconv.FormatInt(s.o.Limits.MaxPartBytes, 10)+" bytes)", http.StatusRequestEntityTooLarge)
		return
	}
	var n int64
	if u.EvidenceState == "not_stored" {
		// The team's storage was full when the upload began (ADR 0043): read the bytes so the
		// client finishes normally, and keep none of them.
		n, err = io.Copy(io.Discard, io.LimitReader(r.Body, remaining))
	} else {
		n, err = s.o.Blob.WritePart(ctx, u.StorageKey, u.Parts, io.LimitReader(r.Body, remaining))
	}
	if err != nil {
		s.log.Warn("upload part", "upload", u.ID, "err", err)
		http.Error(w, "part not stored; send HEAD and retry from the returned offset", http.StatusInternalServerError)
		return
	}
	if n == 0 {
		w.Header().Set("Upload-Offset", strconv.FormatInt(u.Offset, 10))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	newOffset := u.Offset + n
	if err := store.AdvanceUpload(ctx, tx, u.ID, newOffset); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if newOffset == u.Total && u.EvidenceState == "not_stored" {
		if err := store.CompleteUpload(ctx, tx, u, 0, ""); err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
	} else if newOffset == u.Total {
		info, err := s.o.Blob.Complete(ctx, u.StorageKey, u.Parts+1, u.ContentType)
		if err != nil {
			s.log.Error("complete upload", "upload", u.ID, "err", err)
			http.Error(w, "could not assemble the upload", http.StatusInternalServerError)
			return
		}
		if err := store.CompleteUpload(ctx, tx, u, info.Size, info.SHA256); err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if newOffset == u.Total {
		if e, err := s.st.GetEvidenceByID(ctx, u.EvidenceID); err == nil {
			s.touch(ctx, e.ProofID)
		}
	}
	w.Header().Set("Upload-Offset", strconv.FormatInt(newOffset, 10))
	w.Header().Set("Upload-Expires", u.ExpiresAt.UTC().Format(time.RFC1123))
	w.WriteHeader(http.StatusNoContent)
}
