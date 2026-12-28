package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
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

// resolveApp normalizes an app name or id and returns the team's app of that name, spelled as
// registered, creating the app when it is new (ADR 0017). Empty stays empty.
func (s *Server) resolveApp(ctx context.Context, name string) (string, error) {
	v, err := normalizeApp(name)
	if err != nil || v == "" {
		return v, err
	}
	// An app id names the app whatever it is called now, so a rule block that names the id
	// keeps working after a rename (ADR 0020). Ids never create apps.
	if _, err := uuid.Parse(v); err == nil {
		a, _, err := s.loadApp(ctx, v)
		if err != nil {
			return "", err
		}
		v = a.Name
	}
	// A restricted app the caller is not a member of is not found (ADR 0018).
	role, err := s.appRole(ctx, v)
	if err != nil {
		return "", err
	}
	if err := roleErr(role, false, `app "`+v+`"`); err != nil {
		return "", err
	}
	a, created, err := s.st.EnsureAppCreated(ctx, principal(ctx).OrgID, v)
	if err != nil {
		return "", storeErr(err, "app")
	}
	if created {
		s.st.Audit(ctx, principal(ctx).OrgID, string(principal(ctx).Kind), principal(ctx).ID, "app.create", a.ID.String(), map[string]any{"name": a.Name, "by_proof": true})
	}
	return a.Name, nil
}

// normalizeVersion trims a version name and checks it is a short single-line label.
func normalizeVersion(v string) (string, error) {
	v = strings.TrimSpace(v)
	if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", invalid("version must be a single line")
	}
	return v, validateText("version", v, 80)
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
	if err := s.checkProofAccess(ctx, pr, false); err != nil {
		return pr, err
	}
	if p.Repositories != nil && !slices.ContainsFunc(pr.Links, func(l store.Link) bool { return p.AllowsRepository(l.Repository) }) {
		return pr, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may only change proofs linked to its repositories"))
	}
	return pr, nil
}

// loadUnreviewed returns a proof the caller may change whose content may still change: a
// reviewed proof stays as it was reviewed (ADR 0024).
func (s *Server) loadUnreviewed(ctx context.Context, idStr string) (store.Proof, error) {
	pr, err := s.loadWritable(ctx, idStr)
	if err != nil {
		return pr, err
	}
	verdict, by := pr.Review, pr.ReviewerName
	if verdict == "" {
		// The first approval locks it too: that person approved what they saw (ADR 0056).
		rv, err := s.reviewersOf(ctx, pr.ID)
		if err != nil {
			return pr, err
		}
		if rv.Approved == nil {
			return pr, nil
		}
		verdict, by = rv.Approved.Verdict, rv.Approved.Reviewer.Name
	}
	if by == "" {
		by = "a reviewer"
	}
	return pr, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
		"proof %s was %s by %s, so it no longer changes. Prove the change again with a new proof: create_proof with supersedes %q", pr.ID, reviewWords(verdict), by, pr.ID.String()))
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
	if err := s.checkProofAccess(ctx, pr, false); err != nil {
		return nil, err
	}
	if pr.ViewedAt, err = s.st.ProofViewedAt(ctx, viewer(p), id); err != nil {
		return nil, storeErr(err, "proof")
	}
	rd := reader(ctx)
	one := []store.Proof{pr}
	if err := s.st.ProofRefs(ctx, p.OrgID, one, rd); err != nil {
		return nil, storeErr(err, "proof")
	}
	pr = one[0]
	out := s.toProof(s.publicURL(ctx), pr)
	out.CanDelete = canDelete(p, pr)
	if out.Handoff, err = s.toHandoff(ctx, pr); err != nil {
		return nil, storeErr(err, "proof")
	}
	views, err := s.proofLanes(ctx, pr)
	if err != nil {
		return nil, storeErr(err, "lanes")
	}
	out.Lanes = toProofLanes(views)
	rv, err := s.reviewersOf(ctx, id)
	if err != nil {
		return nil, err
	}
	setReviewers(out, rv, me(p))
	if err := s.setRegression(ctx, out, pr); err != nil {
		return nil, storeErr(err, "regression checks")
	}
	return out, nil
}

// viewer is whose viewed state the caller sees: people and the operator have one; agents,
// CI and tokens do not ("").
func viewer(p *auth.Principal) string {
	switch {
	case p == nil:
		return ""
	case p.Kind == auth.KindOperator:
		return "operator"
	case p.Kind == auth.KindUser && p.UserID != uuid.Nil:
		return "user:" + p.UserID.String()
	}
	return ""
}

// canDelete reports whether p may delete the proof: team admins (and the operator) may
// delete any proof of the team; otherwise only its author, or the person who sponsors the
// agent that authored it.
func canDelete(p *auth.Principal, pr store.Proof) bool {
	if p == nil || !p.Can(auth.ScopeProofsWrite) || !p.Has(auth.PermPublish) {
		return false
	}
	if isTeamAdmin(p) {
		return true
	}
	if pr.AuthorKind == p.AuthorKind() && pr.AuthorID == p.ID {
		return true
	}
	return p.Kind == auth.KindUser && p.UserID != uuid.Nil && pr.AuthorKind == "agent" && pr.AuthorSponsorID == p.UserID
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
	version, err := normalizeVersion(m.GetVersion())
	if err != nil {
		return nil, err
	}
	steps, err := toSteps(m.GetSteps())
	if err != nil {
		return nil, err
	}
	refs := m.GetLinks()
	appName := m.GetApp()
	var older store.Proof
	if raw := strings.TrimSpace(m.GetSupersedes()); raw != "" {
		// The earlier proof must be one the caller can read. A new proof without its own
		// app or links answers for the same pull requests (ADR 0024).
		id, err := parseID("supersedes", raw)
		if err != nil {
			return nil, err
		}
		if older, err = s.st.GetProof(ctx, p.OrgID, id); err != nil {
			return nil, storeErr(err, "superseded proof")
		}
		if err := s.checkProofAccess(ctx, older, false); err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("superseded proof not found"))
		}
		if appName == "" {
			appName = older.App
		}
		if len(refs) == 0 {
			for _, l := range older.Links {
				if l.PRNumber > 0 {
					refs = append(refs, &provav1.PullRequestRef{Repository: l.Repository, Number: int32(l.PRNumber)})
				}
			}
		}
	}
	if p.Repositories != nil && len(refs) == 0 {
		return nil, invalid("this credential is limited to repositories: link the proof to one in links")
	}
	type link struct {
		owner, name string
		number      int
	}
	var links []link
	for _, ref := range refs {
		owner, name, n, err := prRef(ref)
		if err != nil {
			return nil, err
		}
		if !p.AllowsRepository(owner + "/" + name) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may not link proofs to "+owner+"/"+name))
		}
		links = append(links, link{owner, name, n})
	}
	// Before anything is created, so a name nobody has leaves no half-made proof behind.
	reviewers, err := s.resolveReviewers(ctx, appName, m.GetReviewers())
	if err != nil {
		return nil, err
	}
	app, err := s.resolveApp(ctx, appName)
	if err != nil {
		return nil, err
	}
	env := m.GetEnvironment()
	id, err := s.st.CreateProof(ctx, store.Proof{
		App: app, SupersedesID: older.ID,
		OrgID: p.OrgID, Title: m.GetTitle(), Summary: m.GetSummary(), Preconditions: m.GetPreconditions(),
		ExpectedResult: m.GetExpectedResult(), ActualResult: m.GetActualResult(), Status: statusNames[m.GetStatus()],
		EnvironmentKind: envNames[env.GetKind()], EnvironmentURL: env.GetUrl(), EnvironmentLabel: env.GetLabel(),
		CommitSHA: m.GetCommitSha(), Version: version, AuthorKind: p.AuthorKind(), AuthorID: p.ID, AuthorName: p.Name, Steps: steps,
	})
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	for _, l := range links {
		if _, err := s.link(ctx, id, l.owner, l.name, l.number, m.GetCommitSha()); err != nil {
			return nil, err
		}
	}
	detail := map[string]any{}
	if len(reviewers) > 0 {
		if err := s.st.AskReviewers(ctx, p.OrgID, id, reviewers, nil, actor(p)); err != nil {
			return nil, storeErr(err, "proof")
		}
		detail["reviewers"] = reviewers
	}
	if older.ID != uuid.Nil {
		// The people asked for the older proof are asked again (ADR 0056).
		if err := s.st.CopyReviewers(ctx, p.OrgID, older.ID, id); err != nil {
			return nil, storeErr(err, "proof")
		}
		detail["supersedes"] = older.ID.String()
		s.touch(ctx, older.ID)
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.create", id.String(), detail)
	s.announce(ctx, store.SlackEventProof, id, slackEventDelay)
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
	pr, err := s.loadUnreviewed(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	if err := validateProofText(m.GetTitle(), m.GetSummary(), m.GetPreconditions(), m.GetExpectedResult(), m.GetActualResult()); err != nil {
		return nil, err
	}
	version, err := normalizeVersion(m.GetVersion())
	if err != nil {
		return nil, err
	}
	u := store.ProofUpdate{
		Version: strp(version),
		Title:   strp(m.GetTitle()), Summary: strp(m.GetSummary()), Preconditions: strp(m.GetPreconditions()),
		ExpectedResult: strp(m.GetExpectedResult()), ActualResult: strp(m.GetActualResult()), CommitSHA: strp(m.GetCommitSha()),
	}
	if m.GetApp() != "" {
		app, err := s.resolveApp(ctx, m.GetApp())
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
	pr, err := s.loadUnreviewed(ctx, m.GetId())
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
	if pr.Status == "draft" && status != "draft" {
		s.announceRequest(ctx, pr, out)
	}
	return connect.NewResponse(&provav1.SetProofStatusResponse{Proof: out, Warnings: append(statusWarnings(status, out), regressionWarnings(status, out)...)}), nil
}

// hasProblem reports whether a video's subtitles say something went wrong.
func hasProblem(cs []*provav1.VideoCaption) bool {
	return slices.ContainsFunc(cs, func(c *provav1.VideoCaption) bool {
		return c.GetKind() == provav1.CaptionKind_CAPTION_KIND_PROBLEM
	})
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
	if len(p.GetLinks()) == 0 && !p.GetWithoutRepository() {
		w = append(w, "The proof is not linked to a pull request, so reviewers will not find it from GitHub. Use LinkPullRequest.")
	}
	unflagged, uploading := 0, 0
	for _, e := range p.GetEvidence() {
		if e.GetKind() == provav1.EvidenceKind_EVIDENCE_KIND_VIDEO && len(e.GetMarkers()) < 2 {
			w = append(w, fmt.Sprintf("Video %q has %d step marker(s): reviewers cannot jump between its steps. Add one marker per action it shows with set_video_markers.", e.GetTitle(), len(e.GetMarkers())))
		}
		if e.GetKind() == provav1.EvidenceKind_EVIDENCE_KIND_VIDEO {
			if len(e.GetCaptions()) == 0 {
				w = append(w, fmt.Sprintf("Video %q has no captions: reviewers are not told what you are trying to achieve or what to expect. Add them with set_video_captions.", e.GetTitle()))
			} else if status == "failed" && !hasProblem(e.GetCaptions()) {
				w = append(w, fmt.Sprintf("The proof failed, but the captions of video %q do not say what went wrong. If it happens in this video, add a caption of kind problem where it shows, with set_video_captions.", e.GetTitle()))
			}
		}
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
		embed := " and they cannot be embedded in the pull request description."
		if p.GetWithoutRepository() {
			embed = "."
		}
		w = append(w, itoa(unflagged)+" evidence item(s) are not flagged synthetic, so the proof is shown as possibly sensitive"+embed)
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

// GetDeletedProof implements ProofService: what is left of a proof deleted for good, for
// old links (ADR 0028). Application access applies as for GetProof.
func (s *Server) GetDeletedProof(ctx context.Context, req *connect.Request[provav1.GetDeletedProofRequest]) (*connect.Response[provav1.GetDeletedProofResponse], error) {
	id, err := parseID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	d, err := s.st.GetDeletedProof(ctx, principal(ctx).OrgID, id)
	if err != nil {
		return nil, storeErr(err, "deleted proof")
	}
	if err := s.checkProofAccess(ctx, store.Proof{App: d.App}, false); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("deleted proof not found"))
	}
	return connect.NewResponse(&provav1.GetDeletedProofResponse{DeletedProof: toDeletedProof(d)}), nil
}

// ListProofs implements ProofService.
func (s *Server) ListProofs(ctx context.Context, req *connect.Request[provav1.ListProofsRequest]) (*connect.Response[provav1.ListProofsResponse], error) {
	p, m := principal(ctx), req.Msg
	f := store.ProofFilter{
		PRNumber: int(m.GetPullRequestNumber()), Status: statusNames[m.GetStatus()], AuthorKind: authorNames[m.GetAuthorKind()],
		PageSize: m.GetPageSize(), PageToken: m.GetPageToken(), App: strings.TrimSpace(m.GetApp()), WithoutApp: m.GetWithoutApp(),
		Folder: folderNames[m.GetFolder()], Viewer: viewer(p), UnviewedOnly: m.GetUnviewedOnly(),
		Review: reviewFilters[m.GetReview()],
	}
	if f.App != "" && f.WithoutApp {
		return nil, invalid("app and without_app cannot be combined")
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
	f.Reader = reader(ctx)
	if m.GetWaitingForMe() {
		if f.WaitingFor = me(p); f.WaitingFor == uuid.Nil {
			return connect.NewResponse(&provav1.ListProofsResponse{Counts: &provav1.ProofCounts{}}), nil
		}
	}
	proofs, next, err := s.st.ListProofs(ctx, p.OrgID, f)
	if err != nil {
		if strings.Contains(err.Error(), "page token") {
			return nil, invalid("invalid page_token")
		}
		return nil, storeErr(err, "proofs")
	}
	if err := s.st.ProofRefs(ctx, p.OrgID, proofs, f.Reader); err != nil {
		return nil, storeErr(err, "proofs")
	}
	origin := s.publicURL(ctx)
	out := &provav1.ListProofsResponse{NextPageToken: next}
	if f.PageToken == "" {
		c, err := s.st.CountProofs(ctx, p.OrgID, f, me(p))
		if err != nil {
			return nil, storeErr(err, "proofs")
		}
		out.Counts = &provav1.ProofCounts{Inbox: int32(c.Inbox), InboxUnviewed: int32(c.InboxUnviewed), Merged: int32(c.Merged), Closed: int32(c.Closed), Deleted: int32(c.Deleted), WaitingForMe: int32(c.Waiting)}
	}
	ids := make([]uuid.UUID, 0, len(proofs))
	for _, pr := range proofs {
		ids = append(ids, pr.ID)
	}
	rv, err := s.st.Reviewers(ctx, p.OrgID, ids)
	if err != nil {
		return nil, storeErr(err, "proofs")
	}
	for _, pr := range proofs {
		v := s.toProof(origin, pr)
		setReviewers(v, rv[pr.ID], me(p))
		v.CanDelete = canDelete(p, pr)
		out.Proofs = append(out.Proofs, v)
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
	rd := reader(ctx)
	apps, err := s.st.ListAppLabels(ctx, principal(ctx).OrgID, owner, name, rd)
	if err != nil {
		return nil, storeErr(err, "apps")
	}
	out := &provav1.ListAppsResponse{}
	for _, a := range apps {
		if a.Name == "" {
			out.WithoutAppCount = int32(a.ProofCount)
			continue
		}
		out.Apps = append(out.Apps, &provav1.App{Name: a.Name, ProofCount: int32(a.ProofCount)})
	}
	return connect.NewResponse(out), nil
}

// DeleteProof implements ProofService. It moves the proof to the trash (ADR 0022); with
// permanent, the proof and its stored evidence objects are deleted for good.
func (s *Server) DeleteProof(ctx context.Context, req *connect.Request[provav1.DeleteProofRequest]) (*connect.Response[provav1.DeleteProofResponse], error) {
	pr, err := s.loadDeletable(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	prs, _ := s.st.PullRequestsOfProof(ctx, pr.ID)
	p := principal(ctx)
	by := store.Actor{Kind: p.AuthorKind(), ID: p.ID, Name: p.Name}
	action := "proof.trash"
	if req.Msg.GetPermanent() {
		action = "proof.delete"
		if err := worker.PurgeProof(ctx, s.st, s.o.Blob, pr.OrgID, pr.ID, by); err != nil {
			return nil, storeErr(err, "proof")
		}
	} else if err := s.st.TrashProof(ctx, pr.OrgID, pr.ID, true, by); err != nil {
		return nil, storeErr(err, "proof")
	}
	for _, id := range prs {
		s.enqueueComment(ctx, id)
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, action, pr.ID.String(), nil)
	return connect.NewResponse(&provav1.DeleteProofResponse{}), nil
}

// RestoreProof implements ProofService: the proof leaves the trash.
func (s *Server) RestoreProof(ctx context.Context, req *connect.Request[provav1.RestoreProofRequest]) (*connect.Response[provav1.RestoreProofResponse], error) {
	pr, err := s.loadDeletable(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.st.TrashProof(ctx, pr.OrgID, pr.ID, false, store.Actor{}); err != nil {
		return nil, storeErr(err, "proof")
	}
	prs, _ := s.st.PullRequestsOfProof(ctx, pr.ID)
	for _, id := range prs {
		s.enqueueComment(ctx, id)
	}
	p := principal(ctx)
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.restore", pr.ID.String(), nil)
	return connect.NewResponse(&provav1.RestoreProofResponse{}), nil
}

// loadDeletable loads a proof the caller may change and delete (ADR 0013).
func (s *Server) loadDeletable(ctx context.Context, id string) (store.Proof, error) {
	pr, err := s.loadWritable(ctx, id)
	if err != nil {
		return pr, err
	}
	if !canDelete(principal(ctx), pr) {
		return pr, connect.NewError(connect.CodePermissionDenied, errors.New("only the proof's author, the person whose agent created it, or a team admin can delete it"))
	}
	return pr, nil
}

// maxMove is how many proofs one MoveProofs call may change.
const maxMove = 200

// MoveProofs implements ProofService. Every proof must be one the caller may change;
// otherwise none move.
func (s *Server) MoveProofs(ctx context.Context, req *connect.Request[provav1.MoveProofsRequest]) (*connect.Response[provav1.MoveProofsResponse], error) {
	m := req.Msg
	if len(m.GetIds()) == 0 {
		return nil, invalid("ids is required")
	}
	if len(m.GetIds()) > maxMove {
		return nil, invalid("at most %d proofs can move at once", maxMove)
	}
	app, err := s.resolveApp(ctx, m.GetApp())
	if err != nil {
		return nil, err
	}
	if role, err := s.appRole(ctx, app); err != nil {
		return nil, err
	} else if err := roleErr(role, true, "app"); err != nil {
		return nil, err
	}
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, raw := range m.GetIds() {
		pr, err := s.loadWritable(ctx, raw)
		if err != nil {
			return nil, err
		}
		// Moving a proof out of a restricted app needs an editor of it.
		if err := s.checkProofAccess(ctx, pr, true); err != nil {
			return nil, err
		}
		if !seen[pr.ID] {
			seen[pr.ID] = true
			ids = append(ids, pr.ID)
		}
	}
	p := principal(ctx)
	// Another application asks other people. An agent's move never settles a proof.
	move := func() error { return s.st.MoveProofs(ctx, p.OrgID, ids, app) }
	if isPerson(p) {
		err = s.changingPeople(ctx, move)
	} else {
		err = move()
	}
	if err != nil {
		return nil, storeErr(err, "proofs")
	}
	for _, id := range ids {
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.move", id.String(), map[string]any{"app": app})
		s.touch(ctx, id)
	}
	return connect.NewResponse(&provav1.MoveProofsResponse{Moved: int32(len(ids))}), nil
}

// SetProofsViewed implements ProofService. Only people (and the operator) have a viewed
// state; other teams' proofs are not_found.
func (s *Server) SetProofsViewed(ctx context.Context, req *connect.Request[provav1.SetProofsViewedRequest]) (*connect.Response[provav1.SetProofsViewedResponse], error) {
	p, m := principal(ctx), req.Msg
	who := viewer(p)
	if who == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only people have a viewed state"))
	}
	if len(m.GetIds()) == 0 {
		return nil, invalid("ids is required")
	}
	if len(m.GetIds()) > maxMove {
		return nil, invalid("at most %d proofs at once", maxMove)
	}
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, raw := range m.GetIds() {
		id, err := parseID("ids", raw)
		if err != nil {
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	n, err := s.st.SetProofsViewed(ctx, p.OrgID, who, ids, m.GetViewed())
	if err != nil {
		return nil, storeErr(err, "proofs")
	}
	if m.GetViewed() && n < len(ids) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("proof not found"))
	}
	return connect.NewResponse(&provav1.SetProofsViewedResponse{}), nil
}
