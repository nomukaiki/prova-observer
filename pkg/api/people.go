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
)

// People in reviews (ADR 0056): owners and reviewers of applications, people asked by name to
// review one proof, and what an approval still needs before the proof has its verdict.

const (
	// maxReviewers is how many people one call may ask, or take off, a proof.
	maxReviewers = 20
	// maxAppPeople is how many owners and reviewers an application has.
	maxAppPeople = 50
)

func actor(p *auth.Principal) store.Actor {
	return store.Actor{Kind: p.AuthorKind(), ID: p.ID, Name: p.Name}
}

// me is the person calling, or uuid.Nil: nothing waits for an agent, a token or the operator.
func me(p *auth.Principal) uuid.UUID {
	if p.Kind == auth.KindUser {
		return p.UserID
	}
	return uuid.Nil
}

func sentBack(verdict string) bool {
	return verdict == store.ReviewRejected || verdict == store.ReviewChangesRequested
}

func (s *Server) reviewersOf(ctx context.Context, proof uuid.UUID) (store.Reviewers, error) {
	rv, err := s.st.Reviewers(ctx, principal(ctx).OrgID, []uuid.UUID{proof})
	return rv[proof], storeErr(err, "proof")
}

// setReviewers puts the reviewers on a proof; user is who "waiting for me" is about.
func setReviewers(out *provav1.Proof, rv store.Reviewers, user uuid.UUID) {
	for _, r := range rv.List {
		x := &provav1.ProofReviewer{Reviewer: toAuthor(r.Reviewer), Source: r.Source, Waiting: r.Waiting, AnyOf: r.AnyOf}
		if r.Source == store.SourceAsked {
			x.AskedBy, x.AskTime = toAuthor(r.AskedBy), tsp(r.AskedAt)
		}
		if v := r.Vote; v != nil {
			x.Review = &provav1.ProofReview{Verdict: reverse(verdictNames, v.Verdict), Reviewer: toAuthor(v.Reviewer), ReviewTime: ts(v.At), Note: v.Note}
		}
		if r.Waiting && user != uuid.Nil && r.Reviewer.ID == user.String() {
			out.WaitingForMe = true
		}
		out.Reviewers = append(out.Reviewers, x)
	}
}

// vote records a verdict on the whole proof, or clears it, and settles the proof when that
// decides it: at once when it is sent back, and once everyone needed has approved otherwise.
func (s *Server) vote(ctx context.Context, p *auth.Principal, pr store.Proof, verdict, note string) error {
	by := actor(p)
	if verdict == "" {
		if err := s.st.ClearVote(ctx, p.OrgID, pr.ID, by.Kind, by.ID); err != nil {
			return storeErr(err, "proof")
		}
		if pr.Review != "" {
			return s.unsettle(ctx, p, pr)
		}
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.review.clear", pr.ID.String(), nil)
		return nil
	}
	if err := s.st.SetVote(ctx, p.OrgID, pr.ID, store.Vote{Reviewer: by, Verdict: verdict, Note: note}); err != nil {
		return storeErr(err, "proof")
	}
	if verdict == store.ReviewApproved {
		if err := s.st.ClearSentBack(ctx, p.OrgID, pr.ID); err != nil {
			return storeErr(err, "proof")
		}
		rv, err := s.reviewersOf(ctx, pr.ID)
		if err != nil {
			return err
		}
		if rv.Needed {
			s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.review.vote", pr.ID.String(), map[string]any{"verdict": verdict})
			if pr.Review != "" {
				// An approval of a proof that was sent back opens it again for the others.
				return storeErr(s.st.ReviewProof(ctx, p.OrgID, pr.ID, "", "", "", "", ""), "proof")
			}
			return nil
		}
	}
	return s.settle(ctx, p, pr, verdict, by, note)
}

// unsettle clears the proof's verdict and the votes that gave it; other approvals stay.
func (s *Server) unsettle(ctx context.Context, p *auth.Principal, pr store.Proof) error {
	if err := s.st.ClearVote(ctx, p.OrgID, pr.ID, pr.ReviewerKind, pr.ReviewerID); err != nil {
		return storeErr(err, "proof")
	}
	if err := s.st.ClearSentBack(ctx, p.OrgID, pr.ID); err != nil {
		return storeErr(err, "proof")
	}
	return s.settle(ctx, p, pr, "", store.Actor{}, "")
}

// laneVote keeps a person's verdict on the whole proof in step with the one they gave in a
// lane: approving a lane counts as their review, and so does sending the proof back.
func (s *Server) laneVote(ctx context.Context, p *auth.Principal, pr store.Proof, verdict, note string, back bool) error {
	by := actor(p)
	if verdict == store.ReviewApproved || (back && sentBack(verdict)) {
		return storeErr(s.st.SetVote(ctx, p.OrgID, pr.ID, store.Vote{Reviewer: by, Verdict: verdict, Note: note}), "proof")
	}
	return storeErr(s.st.ClearVote(ctx, p.OrgID, pr.ID, by.Kind, by.ID), "proof")
}

// changingPeople runs change, which may alter who is asked to review, then settles the
// proofs that waited only for someone who is no longer asked.
func (s *Server) changingPeople(ctx context.Context, change func() error) error {
	held, err := s.st.HeldProofs(ctx, principal(ctx).OrgID)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	for _, id := range held {
		if err := s.recheck(ctx, id); err != nil {
			s.log.Warn("settle proof after its reviewers changed", "proof", id, "err", err)
		}
	}
	return nil
}

// recheck settles a proof as approved when nobody else is needed any more.
func (s *Server) recheck(ctx context.Context, id uuid.UUID) error {
	p := principal(ctx)
	pr, err := s.st.GetProof(ctx, p.OrgID, id)
	if err != nil {
		return err
	}
	rv, err := s.reviewersOf(ctx, id)
	if err != nil {
		return err
	}
	if pr.Review != "" || pr.DeletedAt != nil || pr.Status == "draft" || pr.OpenBlockers > 0 || rv.Needed {
		return nil
	}
	views, err := s.proofLanes(ctx, pr)
	if err != nil {
		return err
	}
	last := rv.Approved
	if slices.ContainsFunc(views, func(v laneView) bool { return v.lane.Required }) {
		overall, summary := lanesVerdict(views)
		if overall != store.ReviewApproved {
			return nil
		}
		if last == nil {
			last = &store.Vote{}
			for _, v := range views {
				for _, r := range []*store.LaneReview{v.agent, v.person} {
					if r != nil && r.ReviewedAt.After(last.At) {
						last = &store.Vote{Reviewer: r.Reviewer, At: r.ReviewedAt}
					}
				}
			}
		}
		last = &store.Vote{Reviewer: last.Reviewer, Note: summary}
	}
	if last == nil {
		return nil
	}
	if err := s.settle(ctx, p, pr, store.ReviewApproved, last.Reviewer, last.Note); err != nil {
		return err
	}
	s.touch(ctx, id)
	return nil
}

// resolveReviewers finds the people named to review a proof of the app called appName: a user
// id, an e-mail address, a name, or "me". Each must be able to review its proofs.
func (s *Server) resolveReviewers(ctx context.Context, appName string, names []string) ([]uuid.UUID, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if len(names) > maxReviewers {
		return nil, invalid("reviewers: at most %d", maxReviewers)
	}
	p := principal(ctx)
	app := uuid.Nil
	if appName = strings.TrimSpace(appName); appName != "" {
		a, err := s.st.GetApp(ctx, p.OrgID, appName, "", reader(ctx))
		// A new app has no restrictions yet; one the caller may not see is refused when the
		// proof is created.
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, storeErr(err, "app")
		}
		app = a.ID
	}
	people, err := s.st.AppPeople(ctx, p.OrgID, app)
	if err != nil {
		return nil, storeErr(err, "people")
	}
	var able []string
	for _, x := range people {
		if x.CanReview {
			able = append(able, x.Name)
		}
	}
	who := "Nobody in this team can review it."
	if n := len(able); n > maxReviewers {
		who = fmt.Sprintf("Who can review it: %s and %d more.", strings.Join(able[:maxReviewers], ", "), n-maxReviewers)
	} else if n > 0 {
		who = "Who can review it: " + strings.Join(able, ", ") + "."
	}
	var out []uuid.UUID
	for _, raw := range names {
		found := matchPeople(people, p.UserID, raw)
		if len(found) > 1 {
			// Someone who cannot review is not who was meant.
			if ok := slices.DeleteFunc(slices.Clone(found), func(x store.AppPerson) bool { return !x.CanReview }); len(ok) > 0 {
				found = ok
			}
		}
		switch {
		case len(found) == 0 && strings.EqualFold(strings.TrimSpace(raw), "me"):
			return nil, invalid("reviewers: this credential acts for no person, so \"me\" names nobody. %s", who)
		case len(found) == 0:
			return nil, invalid("reviewers: nobody in this team is called %q. %s", clipName(raw), who)
		case len(found) > 1:
			var ids []string
			for _, x := range found {
				ids = append(ids, fmt.Sprintf("%s (%s)", x.Name, x.UserID))
			}
			return nil, invalid("reviewers: %q could be %s. Use the id", clipName(raw), strings.Join(ids, " or "))
		case !found[0].CanReview:
			return nil, invalid("reviewers: %s %s, so cannot review it. %s", found[0].Name, found[0].Reason, who)
		}
		if !slices.Contains(out, found[0].UserID) {
			out = append(out, found[0].UserID)
		}
	}
	return out, nil
}

func clipName(v string) string {
	if r := []rune(v); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return v
}

// matchPeople returns who v names: exact matches when there are any, else people with v as
// their first names.
func matchPeople(people []store.AppPerson, self uuid.UUID, v string) []store.AppPerson {
	v = strings.TrimPrefix(strings.TrimSpace(v), "@")
	if v == "" {
		return nil
	}
	var exact, first []store.AppPerson
	for _, x := range people {
		switch {
		case strings.EqualFold(v, "me"):
			if self != uuid.Nil && x.UserID == self {
				exact = append(exact, x)
			}
		case strings.EqualFold(v, x.UserID.String()), strings.EqualFold(v, x.Email), strings.EqualFold(v, x.Name):
			exact = append(exact, x)
		case strings.HasPrefix(strings.ToLower(x.Name), strings.ToLower(v)+" "):
			first = append(first, x)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return first
}

// RequestReview implements ProofService.
func (s *Server) RequestReview(ctx context.Context, req *connect.Request[provav1.RequestReviewRequest]) (*connect.Response[provav1.RequestReviewResponse], error) {
	p, m := principal(ctx), req.Msg
	if len(m.GetReviewers()) == 0 && len(m.GetRemove()) == 0 {
		return nil, invalid("reviewers is required")
	}
	if len(m.GetRemove()) > maxReviewers {
		return nil, invalid("remove: at most %d", maxReviewers)
	}
	if len(m.GetRemove()) > 0 && !isPerson(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only people take a reviewer off a proof"))
	}
	pr, err := s.loadWritable(ctx, m.GetId())
	if err != nil {
		return nil, err
	}
	if len(m.GetRemove()) > 0 {
		if err := s.checkProofAccess(ctx, pr, true); err != nil {
			return nil, err
		}
	}
	before, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case pr.DeletedAt != nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("restore the proof before asking someone to review it"))
	case pr.Review != "":
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("proof %s was already %s by %s", pr.ID, reviewWords(pr.Review), pr.ReviewerName))
	case len(before.GetSupersededBy()) > 0:
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("proof %s was replaced by %s: ask for a review of that one", pr.ID, before.GetSupersededBy()[0].GetId()))
	case pr.Folder != store.FolderInbox:
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("proof %s is archived, so it waits for no review", pr.ID))
	}
	add, err := s.resolveReviewers(ctx, pr.App, m.GetReviewers())
	if err != nil {
		return nil, err
	}
	var remove []uuid.UUID
	for _, v := range m.GetRemove() {
		id, err := parseID("remove", v)
		if err != nil {
			return nil, err
		}
		if slices.Contains(add, id) {
			return nil, invalid("the same person is in reviewers and in remove")
		}
		remove = append(remove, id)
	}
	if err := s.changingPeople(ctx, func() error { return s.st.AskReviewers(ctx, p.OrgID, pr.ID, add, remove, actor(p)) }); err != nil {
		return nil, storeErr(err, "proof")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.reviewers", pr.ID.String(), map[string]any{"asked": add, "removed": remove})
	out, err := s.getProof(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	// Only news is announced: someone who already had to review it is not told twice.
	if waitsForNew(before, out) {
		s.announceRequest(ctx, pr, out)
	}
	return connect.NewResponse(&provav1.RequestReviewResponse{Proof: out}), nil
}

func waitsForNew(before, after *provav1.Proof) bool {
	was := map[string]bool{}
	for _, r := range before.GetReviewers() {
		was[r.GetReviewer().GetId()] = r.GetWaiting()
	}
	return slices.ContainsFunc(after.GetReviewers(), func(r *provav1.ProofReviewer) bool {
		return r.GetWaiting() && !was[r.GetReviewer().GetId()]
	})
}

// announceRequest tells the app's Slack channels who a proof waits for.
func (s *Server) announceRequest(ctx context.Context, pr store.Proof, out *provav1.Proof) {
	if !slices.ContainsFunc(out.GetReviewers(), (*provav1.ProofReviewer).GetWaiting) {
		return
	}
	s.announceEvent(ctx, store.SlackEvent{Kind: store.SlackEventRequest, ID: pr.ID, Fresh: time.Since(pr.CreatedAt) < slackEventDelay}, 15*time.Second)
}

func toPerson(p *auth.Principal, x store.AppPerson) *provav1.ApplicationPerson {
	out := &provav1.ApplicationPerson{UserId: x.UserID.String(), Name: x.Name, Owner: x.Owner, Reviewer: x.Reviewer, CanReview: x.CanReview, Reason: x.Reason}
	if isPerson(p) {
		out.Email = x.Email
	}
	return out
}

// addPeople fills in the owners and reviewers of applications, and how many of their proofs
// wait for the caller.
func (s *Server) addPeople(ctx context.Context, apps ...*provav1.Application) error {
	p := principal(ctx)
	people, err := s.st.NamedPeople(ctx, p.OrgID)
	if err != nil {
		return storeErr(err, "people")
	}
	waiting := map[string]int{}
	if id := me(p); id != uuid.Nil {
		if waiting, err = s.st.WaitingCounts(ctx, p.OrgID, id); err != nil {
			return storeErr(err, "proofs")
		}
	}
	for _, a := range apps {
		id, _ := uuid.Parse(a.GetId())
		for _, x := range people[id] {
			a.People = append(a.People, toPerson(p, x))
		}
		a.WaitingForMeCount = int32(waiting[strings.ToLower(a.GetName())])
	}
	return nil
}

// SetApplicationPeople implements ApplicationService.
func (s *Server) SetApplicationPeople(ctx context.Context, req *connect.Request[provav1.SetApplicationPeopleRequest]) (*connect.Response[provav1.SetApplicationPeopleResponse], error) {
	p, m := principal(ctx), req.Msg
	id, err := parseID("id", m.GetId())
	if err != nil {
		return nil, err
	}
	a, err := s.editableApp(ctx, id.String())
	if err != nil {
		return nil, err
	}
	if r := m.GetReviewRule(); r != "" && r != store.ReviewRuleOne && r != store.ReviewRuleAll {
		return nil, invalid("review_rule must be one or all")
	}
	if len(m.GetPeople()) > maxAppPeople {
		return nil, invalid("people: at most %d", maxAppPeople)
	}
	team, err := s.st.AppPeople(ctx, p.OrgID, a.ID)
	if err != nil {
		return nil, storeErr(err, "people")
	}
	var people []store.AppPerson
	names := []map[string]any{}
	for _, in := range m.GetPeople() {
		uid, err := parseID("user_id", in.GetUserId())
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(team, func(x store.AppPerson) bool { return x.UserID == uid })
		switch {
		case i < 0:
			return nil, invalid("%s is not in this team", uid)
		case slices.ContainsFunc(people, func(x store.AppPerson) bool { return x.UserID == uid }):
			return nil, invalid("%s is listed twice", team[i].Name)
		case !in.GetOwner() && !in.GetReviewer():
			return nil, invalid("%s must be an owner, a reviewer or both", team[i].Name)
		case !team[i].CanReview && !team[i].Owner && !team[i].Reviewer:
			return nil, invalid("%s %s, so cannot be asked to review its proofs", team[i].Name, team[i].Reason)
		}
		people = append(people, store.AppPerson{UserID: uid, Owner: in.GetOwner(), Reviewer: in.GetReviewer()})
		names = append(names, map[string]any{"user": uid.String(), "owner": in.GetOwner(), "reviewer": in.GetReviewer()})
	}
	if err := s.changingPeople(ctx, func() error { return s.st.SetAppPeople(ctx, p.OrgID, a.ID, people, m.GetReviewRule()) }); err != nil {
		return nil, storeErr(err, "application")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "app.people", a.ID.String(), map[string]any{"people": names, "review_rule": m.GetReviewRule()})
	a, repos, err := s.loadApp(ctx, a.ID.String())
	if err != nil {
		return nil, err
	}
	full, err := s.fullApplication(ctx, a, repos)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&provav1.SetApplicationPeopleResponse{Application: full}), nil
}

// ListReviewers implements ApplicationService.
func (s *Server) ListReviewers(ctx context.Context, req *connect.Request[provav1.ListReviewersRequest]) (*connect.Response[provav1.ListReviewersResponse], error) {
	p := principal(ctx)
	app := uuid.Nil
	if ref := strings.TrimSpace(req.Msg.GetApplication()); ref != "" {
		a, _, err := s.loadApp(ctx, ref)
		if err != nil {
			return nil, err
		}
		app = a.ID
	}
	people, err := s.st.AppPeople(ctx, p.OrgID, app)
	if err != nil {
		return nil, storeErr(err, "people")
	}
	out := &provav1.ListReviewersResponse{}
	for _, x := range people {
		out.People = append(out.People, toPerson(p, x))
	}
	return connect.NewResponse(out), nil
}
