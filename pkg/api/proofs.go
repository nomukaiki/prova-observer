package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// commentDebounce batches PR comment updates while an agent is still adding evidence.
const commentDebounce = 30 * time.Second

func principal(ctx context.Context) *auth.Principal { return auth.From(ctx) }

func toSteps(in []*provav1.ProofStep) ([]store.Step, error) {
	if len(in) > 100 {
		return nil, invalid("a proof has at most 100 steps")
	}
	out := make([]store.Step, 0, len(in))
	for i, st := range in {
		if strings.TrimSpace(st.GetAction()) == "" {
			return nil, invalid("steps[%d].action is required", i)
		}
		for _, f := range []string{st.GetAction(), st.GetExpected(), st.GetActual()} {
			if err := validateText("step text", f, 4000); err != nil {
				return nil, err
			}
		}
		out = append(out, store.Step{Action: st.GetAction(), Expected: st.GetExpected(), Actual: st.GetActual(), Status: statusNames[st.GetStatus()]})
	}
	return out, nil
}

// normalizeApp trims an app name and checks it is a short single-line label.
func normalizeApp(v string) (string, error) {
	v = strings.TrimSpace(v)
	if len(v) > 64 {
		return "", invalid("app is longer than 64 bytes")
	}
	if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", invalid("app must be a single line")
	}
	return v, nil
}

func validateProofText(title, summary, pre, expected, actual string) error {
	if err := validateText("title", title, 300); err != nil {
		return err
	}
	for name, v := range map[string]string{"summary": summary, "preconditions": pre, "expected_result": expected, "actual_result": actual} {
		if err := validateText(name, v, 20000); err != nil {
			return err
		}
	}
	return nil
}

// loadWritable returns a proof the caller may change. Callers limited to repositories
// (API tokens, CI policies) may only change proofs linked to one of them.
func (s *Server) loadWritable(ctx context.Context, idStr string) (store.Proof, error) {
	p := principal(ctx)
	id, err := parseID("id", idStr)
	if err != nil {
		return store.Proof{}, err
	}
	pr, err := s.st.GetProof(ctx, p.OrgID, id)
	if err != nil {
		return pr, storeErr(err, "proof")
	}
	if p.Repositories != nil && !slices.ContainsFunc(pr.Links, func(l store.Link) bool { return p.AllowsRepository(l.Repository) }) {
		return pr, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may only change proofs linked to its repositories"))
	}
	return pr, nil
}

// touch schedules PR comment updates for every pull request the proof links to.
func (s *Server) touch(ctx context.Context, proofID uuid.UUID) {
	prs, err := s.st.PullRequestsOfProof(ctx, proofID)
	if err != nil {
		s.log.Warn("list pull requests of proof", "err", err)
		return
	}
	for _, id := range prs {
		s.enqueueComment(ctx, id)
	}
}

func (s *Server) enqueueComment(ctx context.Context, prID uuid.UUID) {
	if s.o.GitHub == nil {
		return
	}
	if err := s.st.Enqueue(ctx, store.JobPRComment, prID.String(), map[string]string{"pull_request_id": prID.String()}, commentDebounce); err != nil {
		s.log.Warn("enqueue pr comment", "err", err)
	}
}

func (s *Server) getProof(ctx context.Context, id uuid.UUID) (*provav1.Proof, error) {
	p := principal(ctx)
	pr, err := s.st.GetProof(ctx, p.OrgID, id)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	return s.toProof(s.publicURL(ctx), pr), nil
}

// CreateProof implements ProofService.
func (s *Server) CreateProof(ctx context.Context, req *connect.Request[provav1.CreateProofRequest]) (*connect.Response[provav1.CreateProofResponse], error) {
	p, m := principal(ctx), req.Msg
	if strings.TrimSpace(m.GetTitle()) == "" {
		return nil, invalid("title is required")
	}
	if err := validateProofText(m.GetTitle(), m.GetSummary(), m.GetPreconditions(), m.GetExpectedResult(), m.GetActualResult()); err != nil {
		return nil, err
	}
	steps, err := toSteps(m.GetSteps())
	if err != nil {
		return nil, err
	}
	if p.Repositories != nil && len(m.GetLinks()) == 0 {
		return nil, invalid("this credential is limited to repositories: link the proof to one in links")
	}
	type link struct {
		owner, name string
		number      int
	}
	var links []link
	for _, ref := range m.GetLinks() {
		owner, name, n, err := prRef(ref)
		if err != nil {
			return nil, err
		}
		if !p.AllowsRepository(owner + "/" + name) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may not link proofs to "+owner+"/"+name))
		}
		links = append(links, link{owner, name, n})
	}
	app, err := normalizeApp(m.GetApp())
	if err != nil {
		return nil, err
	}
	env := m.GetEnvironment()
	id, err := s.st.CreateProof(ctx, store.Proof{
		App:   app,
		OrgID: p.OrgID, Title: m.GetTitle(), Summary: m.GetSummary(), Preconditions: m.GetPreconditions(),
		ExpectedResult: m.GetExpectedResult(), ActualResult: m.GetActualResult(), Status: statusNames[m.GetStatus()],
		EnvironmentKind: envNames[env.GetKind()], EnvironmentURL: env.GetUrl(), EnvironmentLabel: env.GetLabel(),
		CommitSHA: m.GetCommitSha(), AuthorKind: p.AuthorKind(), AuthorID: p.ID, AuthorName: p.Name, Steps: steps,
	})
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	for _, l := range links {
		if _, err := s.link(ctx, id, l.owner, l.name, l.number, m.GetCommitSha()); err != nil {
			return nil, err
		}
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.create", id.String(), nil)
	out, err := s.getProof(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.CreateProofResponse{Proof: out}), nil
}

func strp(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// UpdateProof implements ProofService. Empty fields stay unchanged.
func (s *Server) UpdateProof(ctx context.Context, req *connect.Request[provav1.UpdateProofRequest]) (*connect.Response[provav1.UpdateProofResponse], error) {
	m := req.Msg
	pr, err := s.loadWritable(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	if err := validateProofText(m.GetTitle(), m.GetSummary(), m.GetPreconditions(), m.GetExpectedResult(), m.GetActualResult()); err != nil {
		return nil, err
	}
	u := store.ProofUpdate{
		Title: strp(m.GetTitle()), Summary: strp(m.GetSummary()), Preconditions: strp(m.GetPreconditions()),
		ExpectedResult: strp(m.GetExpectedResult()), ActualResult: strp(m.GetActualResult()), CommitSHA: strp(m.GetCommitSha()),
	}
	if m.GetApp() != "" {
		app, err := normalizeApp(m.GetApp())
		if err != nil {
			return nil, err
		}
		u.App = &app
	}
	if env := m.GetEnvironment(); env != nil {
		u.EnvironmentKind = strp(envNames[env.GetKind()])
		u.EnvironmentURL = strp(env.GetUrl())
		u.EnvironmentLabel = strp(env.GetLabel())
	}
	if m.GetStepsSet() {
		steps, err := toSteps(m.GetSteps())
		if err != nil {
			return nil, err
		}
		u.Steps = &steps
	}
	if err := s.st.UpdateProof(ctx, pr.OrgID, pr.ID, u); err != nil {
		return nil, storeErr(err, "proof")
	}
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.UpdateProofResponse{Proof: out}), nil
}

// SetProofStatus implements ProofService.
func (s *Server) SetProofStatus(ctx context.Context, req *connect.Request[provav1.SetProofStatusRequest]) (*connect.Response[provav1.SetProofStatusResponse], error) {
	m := req.Msg
	status, ok := statusNames[m.GetStatus()]
	if !ok {
		return nil, invalid("status must be draft, passed, failed or blocked")
	}
	pr, err := s.loadWritable(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	if err := validateText("actual_result", m.GetActualResult(), 20000); err != nil {
		return nil, err
	}
	if err := s.st.UpdateProof(ctx, pr.OrgID, pr.ID, store.ProofUpdate{Status: &status, ActualResult: strp(m.GetActualResult())}); err != nil {
		return nil, storeErr(err, "proof")
	}
	p := principal(ctx)
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.status", pr.ID.String(), map[string]any{"status": status})
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.SetProofStatusResponse{Proof: out, Warnings: statusWarnings(status, out)}), nil
}

// statusWarnings tells the agent what a reviewer will miss. They never block the call.
func statusWarnings(status string, p *provav1.Proof) []string {
	var w []string
	if status == "passed" {
		if len(p.GetEvidence()) == 0 {
			w = append(w, "The proof is marked passed but has no evidence. Add a screenshot, HTTP exchange or log so reviewers can check it.")
		}
		for i, st := range p.GetSteps() {
			if st.GetStatus() == provav1.ProofStatus_PROOF_STATUS_FAILED {
				w = append(w, "Step "+itoa(i+1)+" is marked failed but the proof is marked passed.")
			}
		}
	}
	if len(p.GetLinks()) == 0 {
		w = append(w, "The proof is not linked to a pull request, so it will not appear on GitHub. Use LinkPullRequest.")
	}
	unflagged, uploading := 0, 0
	for _, e := range p.GetEvidence() {
		if e.GetState() == provav1.EvidenceState_EVIDENCE_STATE_UPLOADING {
			uploading++
		}
		if e.GetDataSource() != provav1.DataSource_DATA_SOURCE_SYNTHETIC {
			unflagged++
		}
	}
	if uploading > 0 {
		w = append(w, itoa(uploading)+" upload(s) are not finished; reviewers will not see them until all bytes arrive.")
	}
	if unflagged > 0 {
		w = append(w, itoa(unflagged)+" evidence item(s) are not flagged synthetic, so the proof is shown as possibly sensitive.")
	}
	return w
}

// GetProof implements ProofService.
func (s *Server) GetProof(ctx context.Context, req *connect.Request[provav1.GetProofRequest]) (*connect.Response[provav1.GetProofResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	out, err := s.getProof(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.GetProofResponse{Proof: out}), nil
}

// ListProofs implements ProofService.
func (s *Server) ListProofs(ctx context.Context, req *connect.Request[provav1.ListProofsRequest]) (*connect.Response[provav1.ListProofsResponse], error) {
	p, m := principal(ctx), req.Msg
	f := store.ProofFilter{
		PRNumber: int(m.GetPullRequestNumber()), Status: statusNames[m.GetStatus()], AuthorKind: authorNames[m.GetAuthorKind()],
		PageSize: m.GetPageSize(), PageToken: m.GetPageToken(), App: strings.TrimSpace(m.GetApp()),
	}
	switch m.GetSensitivity() {
	case provav1.Sensitivity_SENSITIVITY_NON_PRODUCTION:
		f.Sensitivity = "non_production"
	case provav1.Sensitivity_SENSITIVITY_POSSIBLY_SENSITIVE:
		f.Sensitivity = "possibly_sensitive"
	}
	if r := m.GetRepository(); r != "" {
		owner, name, err := store.SplitRepo(r)
		if err != nil {
			return nil, invalid("repository must be OWNER/REPO")
		}
		f.Owner, f.Name = owner, name
	} else if f.PRNumber != 0 {
		return nil, invalid("pull_request_number needs repository")
	}
	proofs, next, err := s.st.ListProofs(ctx, p.OrgID, f)
	if err != nil {
		if strings.Contains(err.Error(), "page token") {
			return nil, invalid("invalid page_token")
		}
		return nil, storeErr(err, "proofs")
	}
	origin := s.publicURL(ctx)
	out := &provav1.ListProofsResponse{NextPageToken: next}
	for _, pr := range proofs {
		out.Proofs = append(out.Proofs, s.toProof(origin, pr))
	}
	return connect.NewResponse(out), nil
}

// ListApps implements ProofService.
func (s *Server) ListApps(ctx context.Context, req *connect.Request[provav1.ListAppsRequest]) (*connect.Response[provav1.ListAppsResponse], error) {
	var owner, name string
	if r := req.Msg.GetRepository(); r != "" {
		var err error
		if owner, name, err = store.SplitRepo(r); err != nil {
			return nil, invalid("repository must be OWNER/REPO")
		}
	}
	apps, err := s.st.ListApps(ctx, principal(ctx).OrgID, owner, name)
	if err != nil {
		return nil, storeErr(err, "apps")
	}
	out := &provav1.ListAppsResponse{}
	for _, a := range apps {
		out.Apps = append(out.Apps, &provav1.App{Name: a.Name, ProofCount: int32(a.ProofCount)})
	}
	return connect.NewResponse(out), nil
}

// DeleteProof implements ProofService. Stored evidence objects are deleted too.
func (s *Server) DeleteProof(ctx context.Context, req *connect.Request[provav1.DeleteProofRequest]) (*connect.Response[provav1.DeleteProofResponse], error) {
	pr, err := s.loadWritable(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	prs, _ := s.st.PullRequestsOfProof(ctx, pr.ID)
	keys, err := s.st.DeleteProof(ctx, pr.OrgID, pr.ID)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	for _, k := range keys {
		if err := s.o.Blob.Delete(ctx, k); err != nil {
			s.log.Warn("delete evidence object", "key", k, "err", err)
		}
	}
	for _, id := range prs {
		s.enqueueComment(ctx, id)
	}
	p := principal(ctx)
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.delete", pr.ID.String(), nil)
	return connect.NewResponse(&provav1.DeleteProofResponse{}), nil
}
