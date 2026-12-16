package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/experts"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Review lanes (ADR 0044): an application's own kinds of review. People who edit the app
// manage them; anyone who reads the app reads them, so reviewer agents fetch their brief.

const (
	maxLaneName        = 60
	maxLaneDescription = 1000
)

func toCriterion(c store.Criterion) *provav1.ReviewCriterion {
	return &provav1.ReviewCriterion{Id: c.ID, Title: c.Title, Description: c.Description,
		Severity: reverse(severityNames, c.Severity), Category: reverse(categoryNames, c.Category)}
}

func toLane(l store.Lane) *provav1.ReviewLane {
	out := &provav1.ReviewLane{
		Id: l.ID.String(), ApplicationId: idOrEmpty(l.AppID), Name: l.Name, Description: l.Description,
		Instructions: l.Instructions, Required: l.Required, SignOff: l.SignOff,
		CreateTime: ts(l.CreatedAt), UpdateTime: ts(l.UpdatedAt),
	}
	if l.ID == uuid.Nil {
		out.Id, out.CreateTime, out.UpdateTime = "", nil, nil
	}
	for _, c := range l.Criteria {
		out.Criteria = append(out.Criteria, toCriterion(c))
	}
	for _, id := range l.ReviewerIDs {
		out.ReviewerIds = append(out.ReviewerIds, id.String())
	}
	if src := l.Source; src != nil {
		out.Source = &provav1.ExpertSource{Location: src.Location, Name: src.Name, Version: src.Version, Ref: src.Ref,
			Digest: src.Digest, License: src.License, Homepage: src.Homepage, Modified: src.Modified}
	}
	return out
}

// laneFields checks what a person typed into a lane and copies it onto l.
func (s *Server) laneFields(ctx context.Context, l *store.Lane, in *provav1.ReviewLane) error {
	l.Name = strings.TrimSpace(in.GetName())
	l.Description = strings.TrimSpace(in.GetDescription())
	l.Instructions = strings.TrimSpace(in.GetInstructions())
	l.Required = in.GetRequired()
	l.SignOff = in.GetSignOff()
	if l.SignOff == "" {
		l.SignOff = store.SignOffAny
	}
	switch {
	case l.Name == "" || utf8.RuneCountInString(l.Name) > maxLaneName:
		return invalid("name is required (at most %d characters)", maxLaneName)
	case utf8.RuneCountInString(l.Description) > maxLaneDescription:
		return invalid("description: at most %d characters", maxLaneDescription)
	case utf8.RuneCountInString(l.Instructions) > experts.MaxInstructions:
		return invalid("instructions: at most %d characters", experts.MaxInstructions)
	case l.SignOff != store.SignOffAny && l.SignOff != store.SignOffPerson:
		return invalid("sign_off must be any or person")
	case len(in.GetCriteria()) > experts.MaxCriteria:
		return invalid("at most %d criteria", experts.MaxCriteria)
	}
	l.Criteria = nil
	seen := map[string]bool{}
	for i, c := range in.GetCriteria() {
		sc := store.Criterion{ID: strings.TrimSpace(c.GetId()), Title: strings.TrimSpace(c.GetTitle()), Description: strings.TrimSpace(c.GetDescription()),
			Severity: severityNames[c.GetSeverity()], Category: categoryNames[c.GetCategory()]}
		if err := experts.CheckCriterion(experts.Criterion(sc)); err != nil {
			return invalid("criteria[%d]: %v", i, err)
		}
		if seen[sc.ID] {
			return invalid("criteria[%d]: id %q twice", i, sc.ID)
		}
		seen[sc.ID] = true
		l.Criteria = append(l.Criteria, sc)
	}
	return s.laneReviewers(ctx, l, in.GetReviewerIds())
}

func (s *Server) laneReviewers(ctx context.Context, l *store.Lane, ids []string) error {
	l.ReviewerIDs = nil
	for _, v := range ids {
		id, err := parseID("reviewer_ids", v)
		if err != nil {
			return err
		}
		a, err := s.st.GetAgent(ctx, l.OrgID, id)
		if err != nil {
			return storeErr(err, "MCP client")
		}
		if !a.HasRole(store.RoleReviewer) {
			return invalid("%s does not have the reviewer role: give it the role in Settings > MCP clients first", a.Name)
		}
		l.ReviewerIDs = append(l.ReviewerIDs, id)
	}
	return nil
}

func lanePeopleOnly(p *auth.Principal) error {
	if !isPerson(p) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only people set up review lanes"))
	}
	return nil
}

// ListReviewLanes implements ReviewLaneService.
func (s *Server) ListReviewLanes(ctx context.Context, req *connect.Request[provav1.ListReviewLanesRequest]) (*connect.Response[provav1.ListReviewLanesResponse], error) {
	a, _, err := s.loadApp(ctx, req.Msg.GetApplication())
	if err != nil {
		return nil, err
	}
	lanes, err := s.st.ListLanes(ctx, a.OrgID, a.ID)
	if err != nil {
		return nil, storeErr(err, "lanes")
	}
	out := &provav1.ListReviewLanesResponse{}
	for _, l := range lanes {
		out.Lanes = append(out.Lanes, toLane(l))
	}
	return connect.NewResponse(out), nil
}

// readableLane loads a lane of an application the caller can see.
func (s *Server) readableLane(ctx context.Context, v string) (store.Lane, error) {
	id, err := parseID("id", v)
	if err != nil {
		return store.Lane{}, err
	}
	l, err := s.st.GetLane(ctx, principal(ctx).OrgID, id)
	if err != nil {
		return l, storeErr(err, "lane")
	}
	if _, _, err := s.loadApp(ctx, l.AppID.String()); err != nil {
		return l, storeErr(store.ErrNotFound, "lane")
	}
	return l, nil
}

// GetReviewLane implements ReviewLaneService.
func (s *Server) GetReviewLane(ctx context.Context, req *connect.Request[provav1.GetReviewLaneRequest]) (*connect.Response[provav1.GetReviewLaneResponse], error) {
	l, err := s.readableLane(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.GetReviewLaneResponse{Lane: toLane(l)}), nil
}

// SaveReviewLane implements ReviewLaneService.
func (s *Server) SaveReviewLane(ctx context.Context, req *connect.Request[provav1.SaveReviewLaneRequest]) (*connect.Response[provav1.SaveReviewLaneResponse], error) {
	p, in := principal(ctx), req.Msg.GetLane()
	if err := lanePeopleOnly(p); err != nil {
		return nil, err
	}
	if in == nil {
		return nil, invalid("lane is required")
	}
	var l store.Lane
	if in.GetId() != "" {
		old, err := s.readableLane(ctx, in.GetId())
		if err != nil {
			return nil, err
		}
		l = old
	} else {
		a, err := s.editableApp(ctx, in.GetApplicationId())
		if err != nil {
			return nil, err
		}
		l = store.Lane{OrgID: p.OrgID, AppID: a.ID}
	}
	if _, err := s.editableApp(ctx, l.AppID.String()); err != nil {
		return nil, err
	}
	before := l
	if err := s.laneFields(ctx, &l, in); err != nil {
		return nil, err
	}
	if l.Source != nil && (l.Instructions != before.Instructions || fmt.Sprint(l.Criteria) != fmt.Sprint(before.Criteria)) {
		src := *l.Source
		src.Modified = true
		l.Source = &src
	}
	saved, err := s.st.SaveLane(ctx, l)
	if err != nil {
		return nil, laneErr(err)
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "lane.save", saved.ID.String(), map[string]any{"name": saved.Name, "app": saved.AppID.String()})
	return connect.NewResponse(&provav1.SaveReviewLaneResponse{Lane: toLane(saved)}), nil
}

func laneErr(err error) error {
	if errors.Is(err, store.ErrLaneExists) {
		return connect.NewError(connect.CodeAlreadyExists, errors.New("the application already has a lane with that name"))
	}
	return storeErr(err, "lane")
}

// DeleteReviewLane implements ReviewLaneService.
func (s *Server) DeleteReviewLane(ctx context.Context, req *connect.Request[provav1.DeleteReviewLaneRequest]) (*connect.Response[provav1.DeleteReviewLaneResponse], error) {
	p := principal(ctx)
	if err := lanePeopleOnly(p); err != nil {
		return nil, err
	}
	l, err := s.readableLane(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if _, err := s.editableApp(ctx, l.AppID.String()); err != nil {
		return nil, err
	}
	if err := s.st.DeleteLane(ctx, p.OrgID, l.ID); err != nil {
		return nil, storeErr(err, "lane")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "lane.delete", l.ID.String(), map[string]any{"name": l.Name})
	return connect.NewResponse(&provav1.DeleteReviewLaneResponse{}), nil
}

// fetchExpert reads a review expert package from GitHub.
func (s *Server) fetchExpert(ctx context.Context, location string) (experts.Fetched, error) {
	loc, err := experts.ParseLocation(location)
	if err != nil {
		return experts.Fetched{}, invalid("location: %v", err)
	}
	fetch := s.o.FetchExpert
	if fetch == nil {
		fetch = func(ctx context.Context, l experts.Location) (experts.Fetched, error) {
			return experts.FetchGitHub(ctx, nil, l)
		}
	}
	f, err := fetch(ctx, loc)
	if err != nil {
		return f, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return f, nil
}

// expertLane is the lane a fetched package makes.
func expertLane(f experts.Fetched) store.Lane {
	m := f.Manifest
	l := store.Lane{Name: m.Title, Description: m.Description, Instructions: f.Instructions, Required: true, SignOff: store.SignOffAny}
	if m.Lane.Required != nil {
		l.Required = *m.Lane.Required
	}
	if m.Lane.SignOff != "" {
		l.SignOff = m.Lane.SignOff
	}
	for _, c := range m.Criteria {
		l.Criteria = append(l.Criteria, store.Criterion(c))
	}
	ref := f.Commit
	if ref == "" {
		ref = f.Location.Ref
	}
	l.Source = &store.LaneSource{Location: f.Location.String(), Name: m.Name, Version: m.Version, Ref: ref,
		Digest: f.Digest, License: m.License, Homepage: m.Homepage}
	return l
}

// PreviewExpert implements ReviewLaneService.
func (s *Server) PreviewExpert(ctx context.Context, req *connect.Request[provav1.PreviewExpertRequest]) (*connect.Response[provav1.PreviewExpertResponse], error) {
	if err := lanePeopleOnly(principal(ctx)); err != nil {
		return nil, err
	}
	f, err := s.fetchExpert(ctx, req.Msg.GetLocation())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.PreviewExpertResponse{Lane: toLane(expertLane(f)), Evidence: f.Manifest.Evidence}), nil
}

// InstallExpert implements ReviewLaneService.
func (s *Server) InstallExpert(ctx context.Context, req *connect.Request[provav1.InstallExpertRequest]) (*connect.Response[provav1.InstallExpertResponse], error) {
	p, m := principal(ctx), req.Msg
	if err := lanePeopleOnly(p); err != nil {
		return nil, err
	}
	a, err := s.editableApp(ctx, m.GetApplication())
	if err != nil {
		return nil, err
	}
	f, err := s.fetchExpert(ctx, m.GetLocation())
	if err != nil {
		return nil, err
	}
	l := expertLane(f)
	l.OrgID, l.AppID = p.OrgID, a.ID
	if m.GetLaneId() != "" {
		old, err := s.readableLane(ctx, m.GetLaneId())
		if err != nil {
			return nil, err
		}
		if old.AppID != a.ID {
			return nil, invalid("lane_id is a lane of another application")
		}
		// Upgrading keeps how the team set the lane up; the package brings what to check.
		l.ID, l.Name, l.Required, l.SignOff, l.ReviewerIDs = old.ID, old.Name, old.Required, old.SignOff, old.ReviewerIDs
	}
	saved, err := s.st.SaveLane(ctx, l)
	if err != nil {
		return nil, laneErr(err)
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "lane.install", saved.ID.String(),
		map[string]any{"location": l.Source.Location, "version": l.Source.Version, "digest": l.Source.Digest})
	return connect.NewResponse(&provav1.InstallExpertResponse{Lane: toLane(saved)}), nil
}

// proofLane loads lane v, which must be a lane of the proof's app.
func (s *Server) proofLane(ctx context.Context, pr store.Proof, v string) (store.Lane, error) {
	id, err := parseID("lane_id", v)
	if err != nil {
		return store.Lane{}, err
	}
	lanes, err := s.st.LanesOfApp(ctx, pr.OrgID, pr.App)
	if err != nil {
		return store.Lane{}, storeErr(err, "lanes")
	}
	for _, l := range lanes {
		if l.ID == id {
			return l, nil
		}
	}
	return store.Lane{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("lane %s is not a review lane of the proof's app", id))
}

// Lane states (ProofLane.state).
const (
	laneWaiting  = "waiting"
	laneSignOff  = "awaiting_sign_off"
	laneApproved = store.ReviewApproved
)

// laneOutcome is the verdict that settles a lane, or "" while it is not settled, and the
// lane's state.
func laneOutcome(l store.Lane, agent, person *store.LaneReview) (verdict, state string) {
	switch {
	case person != nil:
		return person.Verdict, person.Verdict
	case agent != nil && l.SignOff == store.SignOffAny:
		return agent.Verdict, agent.Verdict
	case agent != nil:
		return "", laneSignOff
	}
	return "", laneWaiting
}

// laneView is where a proof stands in its app's lanes.
type laneView struct {
	lane          store.Lane
	agent, person *store.LaneReview
	verdict       string
	state         string
	blockers      int
}

func (s *Server) proofLanes(ctx context.Context, pr store.Proof) ([]laneView, error) {
	lanes, err := s.st.LanesOfApp(ctx, pr.OrgID, pr.App)
	if err != nil || len(lanes) == 0 {
		return nil, err
	}
	reviews, err := s.st.LaneReviews(ctx, pr.OrgID, pr.ID)
	if err != nil {
		return nil, err
	}
	blockers, err := s.st.OpenLaneBlockers(ctx, pr.OrgID, pr.ID)
	if err != nil {
		return nil, err
	}
	out := make([]laneView, 0, len(lanes))
	for _, l := range lanes {
		v := laneView{lane: l, blockers: blockers[l.ID]}
		for i := range reviews {
			r := &reviews[i]
			if r.LaneID != l.ID {
				continue
			}
			if r.ByPerson {
				v.person = r
			} else {
				v.agent = r
			}
		}
		v.verdict, v.state = laneOutcome(l, v.agent, v.person)
		out = append(out, v)
	}
	return out, nil
}

func toLaneReview(r *store.LaneReview) *provav1.ProofReview {
	if r == nil {
		return nil
	}
	return &provav1.ProofReview{Verdict: reverse(verdictNames, r.Verdict), Reviewer: toAuthor(r.Reviewer), ReviewTime: ts(r.ReviewedAt), Note: r.Note}
}

func toProofLanes(views []laneView) []*provav1.ProofLane {
	var out []*provav1.ProofLane
	for _, v := range views {
		out = append(out, &provav1.ProofLane{LaneId: v.lane.ID.String(), Name: v.lane.Name, Required: v.lane.Required, SignOff: v.lane.SignOff,
			State: v.state, AgentReview: toLaneReview(v.agent), PersonReview: toLaneReview(v.person), OpenBlockerCount: int32(v.blockers)})
	}
	return out
}

// lanesVerdict is the proof's verdict from its lanes (ADR 0044): rejected or changes
// requested as soon as a required lane says so, approved once every required lane
// approved, "" otherwise or when no lane is required. note lists each lane's outcome.
func lanesVerdict(views []laneView) (verdict, note string) {
	required, approved, rejected, changes := 0, 0, false, false
	var lines []string
	for _, v := range views {
		if v.lane.Required {
			required++
			switch v.verdict {
			case store.ReviewApproved:
				approved++
			case store.ReviewRejected:
				rejected = true
			case store.ReviewChangesRequested:
				changes = true
			}
		}
		line := fmt.Sprintf("- %s: %s", v.lane.Name, laneWords(v))
		r := v.person
		if r == nil {
			r = v.agent
		}
		if r != nil && r.Note != "" {
			line += ": " + strings.ReplaceAll(strings.TrimSpace(r.Note), "\n", " ")
		}
		lines = append(lines, line)
	}
	switch {
	case required == 0:
		return "", ""
	case rejected:
		verdict = store.ReviewRejected
	case changes:
		verdict = store.ReviewChangesRequested
	case approved == required:
		verdict = store.ReviewApproved
	default:
		return "", ""
	}
	note = "Review lanes:\n" + strings.Join(lines, "\n")
	if len(note) > maxReviewNote {
		note = note[:maxReviewNote-3] + "..."
		for !utf8.ValidString(note) {
			note = note[:len(note)-4] + "..."
		}
	}
	return verdict, note
}

func laneWords(v laneView) string {
	by := ""
	r := v.person
	if r == nil {
		r = v.agent
	}
	if r != nil && r.Reviewer.Name != "" {
		by = " by " + r.Reviewer.Name
	}
	switch v.state {
	case laneWaiting:
		return "not reviewed yet"
	case laneSignOff:
		return reviewWords(v.agent.Verdict) + by + ", waiting for a person to confirm"
	}
	return reviewWords(v.verdict) + by
}
