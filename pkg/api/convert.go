package api

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

var statusNames = map[provav1.ProofStatus]string{
	provav1.ProofStatus_PROOF_STATUS_DRAFT:   "draft",
	provav1.ProofStatus_PROOF_STATUS_PASSED:  "passed",
	provav1.ProofStatus_PROOF_STATUS_FAILED:  "failed",
	provav1.ProofStatus_PROOF_STATUS_BLOCKED: "blocked",
}

var envNames = map[provav1.EnvironmentKind]string{
	provav1.EnvironmentKind_ENVIRONMENT_KIND_LOCAL:   "local",
	provav1.EnvironmentKind_ENVIRONMENT_KIND_PREVIEW: "preview",
	provav1.EnvironmentKind_ENVIRONMENT_KIND_CI:      "ci",
}

var kindNames = map[provav1.EvidenceKind]string{
	provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT:    "screenshot",
	provav1.EvidenceKind_EVIDENCE_KIND_VIDEO:         "video",
	provav1.EvidenceKind_EVIDENCE_KIND_HTTP_EXCHANGE: "http_exchange",
	provav1.EvidenceKind_EVIDENCE_KIND_LOG:           "log",
	provav1.EvidenceKind_EVIDENCE_KIND_NOTE:          "note",
	provav1.EvidenceKind_EVIDENCE_KIND_FILE:          "file",
}

var sourceNames = map[provav1.DataSource]string{
	provav1.DataSource_DATA_SOURCE_UNSPECIFIED: "unspecified",
	provav1.DataSource_DATA_SOURCE_SYNTHETIC:   "synthetic",
	provav1.DataSource_DATA_SOURCE_PRODUCTION:  "production",
}

var authorNames = map[provav1.AuthorKind]string{
	provav1.AuthorKind_AUTHOR_KIND_USER:  "user",
	provav1.AuthorKind_AUTHOR_KIND_AGENT: "agent",
	provav1.AuthorKind_AUTHOR_KIND_CI:    "ci",
	provav1.AuthorKind_AUTHOR_KIND_TOKEN: "token",
}

var folderNames = map[provav1.ProofFolder]string{
	provav1.ProofFolder_PROOF_FOLDER_INBOX:    store.FolderInbox,
	provav1.ProofFolder_PROOF_FOLDER_MERGED:   store.FolderMerged,
	provav1.ProofFolder_PROOF_FOLDER_CLOSED:   store.FolderClosed,
	provav1.ProofFolder_PROOF_FOLDER_DELETED:  store.FolderDeleted,
	provav1.ProofFolder_PROOF_FOLDER_ARCHIVED: store.FolderArchived,
}

func reverse[K comparable](m map[K]string, v string) K {
	for k, name := range m {
		if name == v {
			return k
		}
	}
	var zero K
	return zero
}

func ts(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func tsp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func invalid(format string, a ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, a...))
}

func parseID(field, s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, invalid("%s must be an id", field)
	}
	return id, nil
}

// storeErr maps store errors to Connect codes.
func storeErr(err error, what string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s not found", what))
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		return err
	}
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}

func (s *Server) proofURL(origin string, id uuid.UUID) string {
	return origin + "/proofs/" + id.String()
}

func (s *Server) toProof(origin string, p store.Proof) *provav1.Proof {
	out := &provav1.Proof{
		Id:             p.ID.String(),
		Title:          p.Title,
		Summary:        p.Summary,
		Preconditions:  p.Preconditions,
		ExpectedResult: p.ExpectedResult,
		ActualResult:   p.ActualResult,
		Status:         reverse(statusNames, p.Status),
		Environment: &provav1.Environment{
			Kind:  reverse(envNames, p.EnvironmentKind),
			Url:   p.EnvironmentURL,
			Label: p.EnvironmentLabel,
		},
		CommitSha:         p.CommitSHA,
		Version:           p.Version,
		WithoutRepository: p.WithoutRepository,
		App:               p.App,
		Author:            &provav1.Author{Kind: reverse(authorNames, p.AuthorKind), Id: p.AuthorID, DisplayName: p.AuthorName},
		EvidenceCount:     int32(p.EvidenceCount),
		Url:               s.proofURL(origin, p.ID),
		CreateTime:        ts(p.CreatedAt),
		UpdateTime:        ts(p.UpdatedAt),
		Folder:            reverse(folderNames, p.Folder),
		Viewed:            p.ViewedAt != nil,
		ViewTime:          tsp(p.ViewedAt),
		DeleteTime:        tsp(p.DeletedAt),
		OpenCommentCount:  int32(p.OpenComments),
		OpenBlockerCount:  int32(p.OpenBlockers),
		Round:             int32(max(p.Round, 1)),
		Review:            s.toReview(p),
		CloseTime:         tsp(p.ClosedAt),
	}
	if p.ClosedAt != nil {
		out.ClosedBy = &provav1.Author{Kind: reverse(authorNames, p.CloserKind), Id: p.CloserID, DisplayName: p.CloserName}
	}
	if p.DeletedAt != nil && p.DeleterKind != "" {
		out.DeletedBy = toAuthor(store.Actor{Kind: p.DeleterKind, ID: p.DeleterID, Name: p.DeleterName})
	}
	if p.Supersedes != nil {
		out.Supersedes = s.toProofRef(origin, *p.Supersedes)
	}
	for _, x := range p.SupersededBy {
		out.SupersededBy = append(out.SupersededBy, s.toProofRef(origin, x))
	}
	if p.Sensitivity == "non_production" {
		out.Sensitivity = provav1.Sensitivity_SENSITIVITY_NON_PRODUCTION
	} else {
		out.Sensitivity = provav1.Sensitivity_SENSITIVITY_POSSIBLY_SENSITIVE
	}
	for _, st := range p.Steps {
		out.Steps = append(out.Steps, &provav1.ProofStep{Action: st.Action, Expected: st.Expected, Actual: st.Actual, Status: reverse(statusNames, st.Status)})
	}
	for _, l := range p.Links {
		out.Links = append(out.Links, &provav1.ProofLink{Repository: l.Repository, PullRequestNumber: int32(l.PRNumber), PullRequestTitle: l.PRTitle, PullRequestUrl: l.PRURL, CommitSha: l.CommitSHA, PullRequestState: l.PRState})
	}
	for _, e := range p.Evidence {
		out.Evidence = append(out.Evidence, s.toEvidence(origin, e))
	}
	for _, e := range p.Previews {
		out.Previews = append(out.Previews, s.toEvidence(origin, e))
	}
	return out
}

func (s *Server) toEvidence(origin string, e store.Evidence) *provav1.Evidence {
	out := &provav1.Evidence{
		Id:          e.ID.String(),
		ProofId:     e.ProofID.String(),
		Step:        int32(e.Step),
		Kind:        reverse(kindNames, e.Kind),
		Title:       e.Title,
		Description: e.Description,
		DataSource:  reverse(sourceNames, e.DataSource),
		ContentType: e.ContentType,
		SizeBytes:   e.SizeBytes,
		Sha256:      e.SHA256,
		Text:        e.Text,
		CreateTime:  ts(e.CreatedAt),
	}
	if e.State == "uploading" {
		out.State = provav1.EvidenceState_EVIDENCE_STATE_UPLOADING
	} else {
		out.State = provav1.EvidenceState_EVIDENCE_STATE_READY
		if e.StorageKey != "" {
			out.Url = s.signBlobURL(origin, e.ID, time.Now().Add(blobURLTTL))
			if s.embeddable(e) {
				out.EmbedUrl = s.embedURL(origin, e)
			}
		}
	}
	for _, m := range e.Markers {
		out.Markers = append(out.Markers, &provav1.VideoMarker{StartMs: m.StartMS, Title: m.Title, Step: int32(m.Step)})
	}
	for _, c := range e.Captions {
		out.Captions = append(out.Captions, &provav1.VideoCaption{StartMs: c.StartMS, Kind: captionKind(c.Kind), Text: c.Text})
	}
	if h := e.HTTP; h != nil {
		x := &provav1.HttpExchange{Method: h.Method, Url: h.URL, RequestBody: h.RequestBody, Status: int32(h.Status), ResponseBody: h.ResponseBody, DurationMs: h.DurationMS}
		for _, kv := range h.RequestHeaders {
			x.RequestHeaders = append(x.RequestHeaders, &provav1.HttpHeader{Name: kv[0], Value: kv[1]})
		}
		for _, kv := range h.ResponseHeaders {
			x.ResponseHeaders = append(x.ResponseHeaders, &provav1.HttpHeader{Name: kv[0], Value: kv[1]})
		}
		out.HttpExchange = x
	}
	return out
}

func toPullRequest(p store.PullRequest) *provav1.PullRequest {
	return &provav1.PullRequest{
		Repository: p.Repository, Number: int32(p.Number), Title: p.Title, State: p.State, AuthorLogin: p.AuthorLogin,
		HeadRef: p.HeadRef, HeadSha: p.HeadSHA, BaseRef: p.BaseRef, Url: p.URL,
		ProofCount: int32(p.ProofCount), PassedCount: int32(p.PassedCount), FailedCount: int32(p.FailedCount),
		UpdateTime: ts(p.UpdatedAt),
	}
}

// prRef resolves a PullRequestRef to "owner/name" and a number. A GitHub URL such as
// https://github.com/acme/web/pull/12 may replace repository and number.
func prRef(ref *provav1.PullRequestRef) (owner, name string, number int, err error) {
	if ref == nil {
		return "", "", 0, invalid("pull_request is required")
	}
	repo, num := ref.GetRepository(), int(ref.GetNumber())
	if u := ref.GetUrl(); u != "" {
		pu, perr := url.Parse(u)
		parts := strings.Split(strings.Trim(pu.Path, "/"), "/")
		if perr != nil || !strings.EqualFold(pu.Host, "github.com") || len(parts) < 4 || parts[2] != "pull" {
			return "", "", 0, invalid("pull_request.url must look like https://github.com/OWNER/REPO/pull/NUMBER")
		}
		n, cerr := strconv.Atoi(parts[3])
		if cerr != nil {
			return "", "", 0, invalid("pull_request.url has no pull request number")
		}
		repo, num = parts[0]+"/"+parts[1], n
	}
	owner, name, err = store.SplitRepo(repo)
	if err != nil {
		return "", "", 0, invalid("repository must be OWNER/REPO")
	}
	if num <= 0 {
		return "", "", 0, invalid("pull request number must be positive")
	}
	return owner, name, num, nil
}

func validateText(field, v string, max int) error {
	if len(v) > max {
		return invalid("%s is longer than %d bytes", field, max)
	}
	return nil
}
func itoa(n int) string { return strconv.Itoa(n) }

// toAuthor converts who did something; nil when nobody is recorded.
func toAuthor(a store.Actor) *provav1.Author {
	if a.Kind == "" {
		return nil
	}
	return &provav1.Author{Kind: reverse(authorNames, a.Kind), Id: a.ID, DisplayName: a.Name}
}

// toDeletedProof converts the record of a proof deleted for good (ADR 0028).
func toDeletedProof(d store.DeletedProof) *provav1.DeletedProof {
	out := &provav1.DeletedProof{
		Id:         d.ID.String(),
		Title:      d.Title,
		App:        d.App,
		CreateTime: ts(d.CreatedAt),
		DeleteTime: ts(d.DeletedAt),
		DeletedBy:  toAuthor(d.Deleter),
		PurgeTime:  ts(d.PurgedAt),
		PurgedBy:   toAuthor(d.Purger),
	}
	for _, l := range d.Links {
		out.Links = append(out.Links, &provav1.ProofLink{Repository: l.Repository, PullRequestNumber: int32(l.Number), PullRequestTitle: l.Title, PullRequestUrl: l.URL})
	}
	return out
}
