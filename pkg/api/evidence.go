package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"sort"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// storageKey is where an evidence object lives: team/proof/evidence.
func storageKey(org, proof, evidence uuid.UUID) string {
	return org.String() + "/" + proof.String() + "/" + evidence.String()
}

// binaryKinds store their content as an object.
func binaryKind(kind string) bool {
	return kind == "screenshot" || kind == "video" || kind == "file" || kind == "log"
}

func checkContentType(kind, ct string) error {
	if ct == "" {
		return nil
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return invalid("content_type %q is not a media type", ct)
	}
	switch kind {
	case "screenshot":
		if !strings.HasPrefix(mt, "image/") {
			return invalid("a screenshot needs an image/* content_type")
		}
	case "video":
		if !strings.HasPrefix(mt, "video/") {
			return invalid("a video needs a video/* content_type")
		}
	}
	return nil
}

type evidenceMeta struct {
	proofID     string
	step        int32
	kind        provav1.EvidenceKind
	title, desc string
	source      provav1.DataSource
	markers     []*provav1.VideoMarker
}

const (
	maxMarkers     = 100
	maxMarkerTitle = 200
	// maxVideoMS bounds marker and comment times: no proof video runs for a day.
	maxVideoMS = 24 * 3600 * 1000
)

// videoMarkers validates a video's step markers and returns them ordered by start time.
func videoMarkers(in []*provav1.VideoMarker, steps int) ([]store.VideoMarker, error) {
	if len(in) > maxMarkers {
		return nil, invalid("a video takes at most %d markers", maxMarkers)
	}
	out := make([]store.VideoMarker, 0, len(in))
	for i, m := range in {
		title := strings.TrimSpace(m.GetTitle())
		if title == "" {
			return nil, invalid("markers[%d].title is required: say what happens from that moment", i)
		}
		if err := validateText(fmt.Sprintf("markers[%d].title", i), title, maxMarkerTitle); err != nil {
			return nil, err
		}
		if m.GetStartMs() < 0 || m.GetStartMs() > maxVideoMS {
			return nil, invalid("markers[%d].start_ms must be between 0 and %d (milliseconds from the start of the video)", i, maxVideoMS)
		}
		if m.GetStep() < 0 || int(m.GetStep()) > steps {
			return nil, invalid("markers[%d].step must be 0 (none) or 1..%d", i, steps)
		}
		out = append(out, store.VideoMarker{StartMS: m.GetStartMs(), Title: title, Step: int(m.GetStep())})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].StartMS < out[b].StartMS })
	return out, nil
}

// prepare validates the common evidence fields and returns the writable proof.
func (s *Server) prepare(ctx context.Context, m evidenceMeta) (store.Proof, store.Evidence, error) {
	kind, ok := kindNames[m.kind]
	if !ok {
		return store.Proof{}, store.Evidence{}, invalid("kind is required (screenshot, video, http_exchange, log, note or file)")
	}
	if err := validateText("title", m.title, 300); err != nil {
		return store.Proof{}, store.Evidence{}, err
	}
	if err := validateText("description", m.desc, 4000); err != nil {
		return store.Proof{}, store.Evidence{}, err
	}
	pr, err := s.loadUnreviewed(ctx, m.proofID)
	if err != nil {
		return pr, store.Evidence{}, err
	}
	if m.step < 0 || int(m.step) > len(pr.Steps) {
		return pr, store.Evidence{}, invalid("step must be 0 (the whole proof) or 1..%d", len(pr.Steps))
	}
	if len(m.markers) > 0 && kind != "video" {
		return pr, store.Evidence{}, invalid("markers are for videos; leave them out of a %s", kind)
	}
	markers, err := videoMarkers(m.markers, len(pr.Steps))
	if err != nil {
		return pr, store.Evidence{}, err
	}
	return pr, store.Evidence{
		ID: store.NewEvidenceID(), OrgID: pr.OrgID, ProofID: pr.ID, Step: int(m.step), Kind: kind,
		Title: m.title, Description: m.desc, DataSource: sourceNames[m.source], Markers: markers,
	}, nil
}

// AddEvidence implements EvidenceService: inline evidence up to Limits.MaxInlineBytes.
func (s *Server) AddEvidence(ctx context.Context, req *connect.Request[provav1.AddEvidenceRequest]) (*connect.Response[provav1.AddEvidenceResponse], error) {
	m := req.Msg
	pr, e, err := s.prepare(ctx, evidenceMeta{m.GetProofId(), m.GetStep(), m.GetKind(), m.GetTitle(), m.GetDescription(), m.GetDataSource(), m.GetMarkers()})
	if err != nil {
		return nil, err
	}
	switch {
	case e.Kind == "note":
		if strings.TrimSpace(m.GetText()) == "" {
			return nil, invalid("a note needs text")
		}
		if err := validateText("text", m.GetText(), 100000); err != nil {
			return nil, err
		}
		e.Text, e.ContentType = m.GetText(), "text/markdown"
	case e.Kind == "http_exchange":
		x := m.GetHttpExchange()
		if x == nil || x.GetMethod() == "" || x.GetUrl() == "" {
			return nil, invalid("an http_exchange needs http_exchange.method and http_exchange.url")
		}
		if len(x.GetRequestBody())+len(x.GetResponseBody()) > 1<<20 {
			return nil, invalid("http_exchange bodies are limited to 1 MiB together; attach larger bodies as a file")
		}
		h := &store.HTTPExchange{Method: x.GetMethod(), URL: x.GetUrl(), RequestBody: x.GetRequestBody(), Status: int(x.GetStatus()), ResponseBody: x.GetResponseBody(), DurationMS: x.GetDurationMs()}
		for _, kv := range x.GetRequestHeaders() {
			h.RequestHeaders = append(h.RequestHeaders, [2]string{kv.GetName(), kv.GetValue()})
		}
		for _, kv := range x.GetResponseHeaders() {
			h.ResponseHeaders = append(h.ResponseHeaders, [2]string{kv.GetName(), kv.GetValue()})
		}
		e.HTTP, e.ContentType = h, "application/json"
	case e.Kind == "log" && len(m.GetContent()) == 0:
		if m.GetText() == "" {
			return nil, invalid("a log needs text or content")
		}
		if err := validateText("text", m.GetText(), 1<<20); err != nil {
			return nil, err
		}
		e.Text, e.ContentType = m.GetText(), "text/plain"
	default:
		content := m.GetContent()
		if len(content) == 0 {
			return nil, invalid("a %s needs content; use CreateUpload for files over %d bytes", e.Kind, s.o.Limits.MaxInlineBytes)
		}
		if int64(len(content)) > s.o.Limits.MaxInlineBytes {
			return nil, invalid("inline content is limited to %d bytes; use CreateUpload", s.o.Limits.MaxInlineBytes)
		}
		ct := m.GetContentType()
		if ct == "" {
			ct = http.DetectContentType(content)
		}
		if err := checkContentType(e.Kind, ct); err != nil {
			return nil, err
		}
		e.StorageKey, e.ContentType = storageKey(pr.OrgID, pr.ID, e.ID), ct
	}
	if s.storageFull(ctx, pr.OrgID, inlineSize(m)) {
		e = notStored(e)
	} else if e.Kind != "note" && e.Kind != "http_exchange" && !(e.Kind == "log" && len(m.GetContent()) == 0) {
		info, err := s.o.Blob.Put(ctx, e.StorageKey, bytes.NewReader(m.GetContent()), e.ContentType)
		if err != nil {
			s.log.Error("store evidence", "err", err)
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("storage unavailable"))
		}
		e.SizeBytes, e.SHA256 = info.Size, info.SHA256
	}
	saved, err := s.st.CreateEvidence(ctx, e)
	if err != nil {
		if e.StorageKey != "" {
			_ = s.o.Blob.Delete(ctx, e.StorageKey)
		}
		return nil, storeErr(err, "proof")
	}
	s.touch(ctx, pr.ID)
	return connect.NewResponse(&provav1.AddEvidenceResponse{Evidence: s.toEvidence(s.publicURL(ctx), saved)}), nil
}

// CreateUpload implements EvidenceService: it creates the evidence item in state
// uploading and a tus upload to send its bytes to.
func (s *Server) CreateUpload(ctx context.Context, req *connect.Request[provav1.CreateUploadRequest]) (*connect.Response[provav1.CreateUploadResponse], error) {
	m := req.Msg
	pr, e, err := s.prepare(ctx, evidenceMeta{m.GetProofId(), m.GetStep(), m.GetKind(), m.GetTitle(), m.GetDescription(), m.GetDataSource(), m.GetMarkers()})
	if err != nil {
		return nil, err
	}
	if !binaryKind(e.Kind) {
		return nil, invalid("uploads are for screenshots, videos, logs and files; send %s with AddEvidence", e.Kind)
	}
	if m.GetSizeBytes() <= 0 || m.GetSizeBytes() > s.o.Limits.MaxUploadBytes {
		return nil, invalid("size_bytes must be between 1 and %d", s.o.Limits.MaxUploadBytes)
	}
	ct := m.GetContentType()
	if ct == "" {
		ct = blob.ContentTypeFor(m.GetFilename())
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	if err := checkContentType(e.Kind, ct); err != nil {
		return nil, err
	}
	if e.Title == "" {
		e.Title = m.GetFilename()
	}
	e.StorageKey, e.ContentType, e.State, e.SizeBytes = storageKey(pr.OrgID, pr.ID, e.ID), ct, "uploading", m.GetSizeBytes()
	if s.storageFull(ctx, pr.OrgID, m.GetSizeBytes()) {
		e = notStored(e)
	}
	saved, err := s.st.CreateEvidence(ctx, e)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	tok, err := tokens.New(tokens.Upload)
	if err != nil {
		return nil, storeErr(err, "upload")
	}
	up, err := s.st.CreateUpload(ctx, pr.OrgID, saved.ID, m.GetSizeBytes(), tok.SecretHash, s.o.Limits.UploadTTL)
	if err != nil {
		return nil, storeErr(err, "upload")
	}
	origin := s.publicURL(ctx)
	return connect.NewResponse(&provav1.CreateUploadResponse{
		Evidence:    s.toEvidence(origin, saved),
		UploadId:    up.ID.String(),
		UploadUrl:   origin + "/uploads/" + up.ID.String(),
		UploadToken: tok.String(),
		ExpireTime:  ts(up.ExpiresAt),
	}), nil
}

// GetUpload implements EvidenceService.
func (s *Server) GetUpload(ctx context.Context, req *connect.Request[provav1.GetUploadRequest]) (*connect.Response[provav1.GetUploadResponse], error) {
	id, err := parseID("upload_id", req.Msg.GetUploadId())
	if err != nil {
		return nil, err
	}
	u, err := s.st.GetUpload(ctx, principal(ctx).OrgID, id)
	if err != nil {
		return nil, storeErr(err, "upload")
	}
	state := provav1.EvidenceState_EVIDENCE_STATE_UPLOADING
	switch {
	case u.EvidenceState == "not_stored":
		state = provav1.EvidenceState_EVIDENCE_STATE_NOT_STORED
	case u.CompletedAt != nil:
		state = provav1.EvidenceState_EVIDENCE_STATE_READY
	}
	return connect.NewResponse(&provav1.GetUploadResponse{UploadId: u.ID.String(), EvidenceId: u.EvidenceID.String(), Offset: u.Offset, SizeBytes: u.Total, State: state}), nil
}

// GetEvidence implements EvidenceService.
func (s *Server) GetEvidence(ctx context.Context, req *connect.Request[provav1.GetEvidenceRequest]) (*connect.Response[provav1.GetEvidenceResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	e, err := s.st.GetEvidence(ctx, principal(ctx).OrgID, id)
	if err != nil {
		return nil, storeErr(err, "evidence")
	}
	// Evidence of a proof in a restricted app the caller cannot see is not found (ADR 0018).
	if _, err := s.getProof(ctx, e.ProofID); err != nil {
		return nil, storeErr(store.ErrNotFound, "evidence")
	}
	return connect.NewResponse(&provav1.GetEvidenceResponse{Evidence: s.toEvidence(s.publicURL(ctx), e)}), nil
}

// SetVideoMarkers implements EvidenceService: it replaces a video's step markers.
func (s *Server) SetVideoMarkers(ctx context.Context, req *connect.Request[provav1.SetVideoMarkersRequest]) (*connect.Response[provav1.SetVideoMarkersResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	p := principal(ctx)
	e, err := s.st.GetEvidence(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "evidence")
	}
	pr, err := s.loadUnreviewed(ctx, e.ProofID.String())
	if err != nil {
		return nil, err
	}
	if e.Kind != "video" {
		return nil, invalid("markers are for videos; this evidence is a %s", e.Kind)
	}
	markers, err := videoMarkers(req.Msg.GetMarkers(), len(pr.Steps))
	if err != nil {
		return nil, err
	}
	saved, err := s.st.SetVideoMarkers(ctx, p.OrgID, id, markers)
	if err != nil {
		return nil, storeErr(err, "evidence")
	}
	s.touch(ctx, e.ProofID)
	return connect.NewResponse(&provav1.SetVideoMarkersResponse{Evidence: s.toEvidence(s.publicURL(ctx), saved)}), nil
}

// DeleteEvidence implements EvidenceService.
func (s *Server) DeleteEvidence(ctx context.Context, req *connect.Request[provav1.DeleteEvidenceRequest]) (*connect.Response[provav1.DeleteEvidenceResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	p := principal(ctx)
	e, err := s.st.GetEvidence(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "evidence")
	}
	if _, err := s.loadUnreviewed(ctx, e.ProofID.String()); err != nil {
		return nil, err
	}
	key, err := s.st.DeleteEvidence(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "evidence")
	}
	if key != "" {
		if err := s.o.Blob.Delete(ctx, key); err != nil {
			s.log.Warn("delete evidence object", "key", key, "err", err)
		}
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "evidence.delete", id.String(), nil)
	s.touch(ctx, e.ProofID)
	return connect.NewResponse(&provav1.DeleteEvidenceResponse{}), nil
}

// storageFull asks the distribution whether addBytes more would not fit the team's storage
// (ADR 0043). Without the hook, or when it fails, the evidence is stored.
func (s *Server) storageFull(ctx context.Context, org uuid.UUID, addBytes int64) bool {
	if s.o.StorageFull == nil {
		return false
	}
	full, err := s.o.StorageFull(ctx, org, addBytes)
	if err != nil {
		s.log.Error("storage check", "team", org, "err", err)
		return false
	}
	return full
}

// notStored turns evidence about to be created into a record without content: the team's
// storage is full (ADR 0043).
func notStored(e store.Evidence) store.Evidence {
	e.State, e.StorageKey, e.SizeBytes, e.SHA256, e.Text, e.HTTP = "not_stored", "", 0, "", "", nil
	return e
}

// inlineSize is what AddEvidence would store.
func inlineSize(m *provav1.AddEvidenceRequest) int64 {
	n := int64(len(m.GetContent()) + len(m.GetText()))
	if x := m.GetHttpExchange(); x != nil {
		n += int64(len(x.GetRequestBody()) + len(x.GetResponseBody()) + len(x.GetUrl()))
	}
	return n
}
