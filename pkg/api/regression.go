package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Regression checks (ADR 0058): approved proofs are what later changes must not break. An agent
// reads them before it builds, goes through those its change could affect again, and records
// what happened on the new proof. Prova warns about the rest; people decide.

const maxRegressionResults = 200

var regressionNames = map[provav1.RegressionResult]string{
	provav1.RegressionResult_REGRESSION_RESULT_HOLDS:   store.RegressionHolds,
	provav1.RegressionResult_REGRESSION_RESULT_BROKEN:  store.RegressionBroken,
	provav1.RegressionResult_REGRESSION_RESULT_CHANGED: store.RegressionChanged,
}

var checkStates = map[provav1.RegressionCheckState]string{
	provav1.RegressionCheckState_REGRESSION_CHECK_STATE_ACTIVE:   store.CheckActive,
	provav1.RegressionCheckState_REGRESSION_CHECK_STATE_EXCLUDED: store.CheckExcluded,
}

// ListRegressionChecks implements ProofService.
func (s *Server) ListRegressionChecks(ctx context.Context, req *connect.Request[provav1.ListRegressionChecksRequest]) (*connect.Response[provav1.ListRegressionChecksResponse], error) {
	org := principal(ctx).OrgID
	ref := strings.TrimSpace(req.Msg.GetApp())
	if ref == "" {
		if strings.TrimSpace(req.Msg.GetRepository()) == "" {
			return nil, invalid("app or repository is required")
		}
		owner, name, err := store.SplitRepo(strings.TrimSpace(req.Msg.GetRepository()))
		if err != nil {
			return nil, invalid("repository must be OWNER/REPO")
		}
		if _, _, ref, err = s.st.RepositoryWorkflow(ctx, org, owner, name); err != nil {
			return nil, storeErr(err, "repository")
		}
		if ref == "" {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s/%s belongs to no application in Prova, so it has no regression checks", owner, name))
		}
	}
	a, _, err := s.loadApp(ctx, ref)
	if err != nil {
		return nil, err
	}
	checks, err := s.st.RegressionChecks(ctx, org, a.Name)
	if err != nil {
		return nil, storeErr(err, "regression checks")
	}
	out := &provav1.ListRegressionChecksResponse{App: a.Name}
	origin := s.publicURL(ctx)
	for _, c := range checks {
		out.Checks = append(out.Checks, s.toProof(origin, c))
	}
	return connect.NewResponse(out), nil
}

// RecordRegressionResults implements ProofService.
func (s *Server) RecordRegressionResults(ctx context.Context, req *connect.Request[provav1.RecordRegressionResultsRequest]) (*connect.Response[provav1.RecordRegressionResultsResponse], error) {
	p, m := principal(ctx), req.Msg
	pr, err := s.loadUnreviewed(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	if pr.DeletedAt != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("restore the proof before recording results on it"))
	}
	if n := len(m.GetResults()); n == 0 || n > maxRegressionResults {
		return nil, invalid("results must have 1 to %d entries", maxRegressionResults)
	}
	if pr.App == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the proof has no application, so it has no regression checks: set app on it first"))
	}
	recorded, err := s.st.RegressionResults(ctx, p.OrgID, pr.ID, store.Reader{All: true})
	if err != nil {
		return nil, storeErr(err, "regression results")
	}
	var results []store.RegressionResult
	seen := map[uuid.UUID]bool{}
	for i, in := range m.GetResults() {
		id, err := parseID(fmt.Sprintf("results[%d].check_id", i), in.GetCheckId())
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, invalid("results[%d]: check %s is named twice", i, id)
		}
		seen[id] = true
		result, ok := regressionNames[in.GetResult()]
		if !ok && in.GetResult() != provav1.RegressionResult_REGRESSION_RESULT_UNSPECIFIED {
			return nil, invalid("results[%d].result must be holds, broken or changed", i)
		}
		note := strings.TrimSpace(in.GetNote())
		if err := validateText(fmt.Sprintf("results[%d].note", i), note, 4000); err != nil {
			return nil, err
		}
		if note == "" && (result == store.RegressionBroken || result == store.RegressionChanged) {
			return nil, invalid("results[%d].note is required: say what is different now", i)
		}
		// A check recorded earlier may be corrected even if it stopped being one since.
		if !slices.ContainsFunc(recorded, func(r store.RegressionResult) bool { return r.CheckID == id }) {
			if err := s.isCheckFor(ctx, pr, id); err != nil {
				return nil, err
			}
		}
		r := store.RegressionResult{CheckID: id, Result: result, Note: note}
		for _, raw := range in.GetEvidenceIds() {
			eid, err := parseID(fmt.Sprintf("results[%d].evidence_ids", i), raw)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(pr.Evidence, func(e store.Evidence) bool { return e.ID == eid }) {
				return nil, invalid("results[%d]: evidence %s is not on proof %s; attach it there first", i, eid, pr.ID)
			}
			if !slices.Contains(r.EvidenceIDs, eid) {
				r.EvidenceIDs = append(r.EvidenceIDs, eid)
			}
		}
		results = append(results, r)
	}
	if err := s.st.SaveRegressionResults(ctx, pr.ID, results); err != nil {
		return nil, storeErr(err, "regression results")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.regression", pr.ID.String(), map[string]any{"checks": len(results)})
	s.touch(ctx, pr.ID)
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.RecordRegressionResultsResponse{Proof: out}), nil
}

// isCheckFor returns an error unless id is an active check of pr's application.
func (s *Server) isCheckFor(ctx context.Context, pr store.Proof, id uuid.UUID) error {
	c, err := s.st.GetProof(ctx, pr.OrgID, id)
	if err != nil {
		return storeErr(err, "regression check "+id.String())
	}
	if err := s.checkProofAccess(ctx, c, false); err != nil {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("regression check %s not found", id))
	}
	state, err := s.st.CheckState(ctx, pr.OrgID, id)
	if err != nil {
		return storeErr(err, "regression check")
	}
	if c.ID == pr.ID || state != store.CheckActive || !strings.EqualFold(c.App, pr.App) {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("proof %s is not a regression check of application %q; list_regression_checks lists them", id, pr.App))
	}
	return nil
}

// SetRegressionCheck implements ProofService.
func (s *Server) SetRegressionCheck(ctx context.Context, req *connect.Request[provav1.SetRegressionCheckRequest]) (*connect.Response[provav1.SetRegressionCheckResponse], error) {
	p := principal(ctx)
	if !isPerson(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people choose which approved proofs are regression checks"))
	}
	pr, err := s.loadWritable(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.checkProofAccess(ctx, pr, true); err != nil {
		return nil, err
	}
	state, err := s.st.CheckState(ctx, p.OrgID, pr.ID)
	if err != nil {
		return nil, storeErr(err, "proof")
	}
	if state == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("only an approved proof of an application, shipped and not replaced, is a regression check"))
	}
	if err := s.st.SetCheckExcluded(ctx, p.OrgID, pr.ID, req.Msg.GetExcluded()); err != nil {
		return nil, storeErr(err, "proof")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.regression_check", pr.ID.String(), map[string]any{"excluded": req.Msg.GetExcluded()})
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.SetRegressionCheckResponse{Proof: out}), nil
}

// setRegression puts a proof's regression results, the checks it left out and whether it is a
// check itself on out.
func (s *Server) setRegression(ctx context.Context, out *provav1.Proof, pr store.Proof) error {
	state, err := s.st.CheckState(ctx, pr.OrgID, pr.ID)
	if err != nil {
		return err
	}
	out.RegressionCheck = reverse(checkStates, state)
	results, err := s.st.RegressionResults(ctx, pr.OrgID, pr.ID, reader(ctx))
	if err != nil {
		return err
	}
	left, err := s.st.UncheckedChecks(ctx, pr)
	if err != nil {
		return err
	}
	if len(results) == 0 && len(left) == 0 {
		return nil
	}
	origin := s.publicURL(ctx)
	out.Regression = &provav1.ProofRegression{}
	for _, r := range results {
		x := &provav1.RegressionCheckResult{Check: s.toProofRef(origin, r.Check), Result: reverse(regressionNames, r.Result), Note: r.Note}
		for _, id := range r.EvidenceIDs {
			x.EvidenceIds = append(x.EvidenceIds, id.String())
		}
		for _, e := range r.Previews {
			x.ApprovedPreviews = append(x.ApprovedPreviews, s.toEvidence(origin, e))
		}
		out.Regression.Results = append(out.Regression.Results, x)
	}
	for _, c := range left {
		out.Regression.NotChecked = append(out.Regression.NotChecked, s.toProofRef(origin, c))
	}
	return nil
}

// regressionWarnings tells the agent about broken checks and checks it left out.
func regressionWarnings(status string, p *provav1.Proof) []string {
	if status == "draft" || p.GetRegression() == nil {
		return nil
	}
	var w []string
	broken := 0
	for _, r := range p.GetRegression().GetResults() {
		if r.GetResult() == provav1.RegressionResult_REGRESSION_RESULT_BROKEN {
			broken++
		}
	}
	if broken > 0 {
		w = append(w, itoa(broken)+" regression check(s) are broken: this change breaks behaviour that was approved earlier. Fix it, or record changed if the change was asked for.")
	}
	if n := len(p.GetRegression().GetNotChecked()); n > 0 {
		w = append(w, itoa(n)+" approved scenario(s) of this application have no regression result, and the reviewer sees them as not checked. Read them with list_regression_checks and record a result for each one this change could affect.")
	}
	return w
}
