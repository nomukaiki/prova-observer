package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

const (
	vApprove = provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED
	vChanges = provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED
	vNone    = provav1.ReviewVerdict_REVIEW_VERDICT_UNSPECIFIED
)

// peopleEnv is a team with an application and people called by their first names.
type peopleEnv struct {
	*env
	t       *testing.T
	app     *provav1.Application
	people  map[string]*person
	builder provav1connect.ProofServiceClient
}

func newPeopleEnv(t *testing.T, e *env, roles map[string]string) *peopleEnv {
	t.Helper()
	x := &peopleEnv{env: e, t: t, people: map[string]*person{}}
	for name, role := range roles {
		p := e.join(t, e.orgA, role)
		if _, err := e.st.PG.Exec(context.Background(), `UPDATE users SET name = $2 WHERE id = $1`, p.id, name+" "+e.suffix); err != nil {
			t.Fatal(err)
		}
		x.people[name] = p
	}
	x.builder = e.proofs("a.test", x.people["Bob"].agent)
	res, err := e.personApps("a.test", x.people["Bob"]).CreateApplication(context.Background(), connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Shop" + e.suffix, WithoutRepository: true}))
	if err != nil {
		t.Fatal(err)
	}
	x.app = res.Msg.GetApplication()
	return x
}

func (x *peopleEnv) by(name string) provav1connect.ProofServiceClient {
	return x.personProofs("a.test", x.people[name])
}

func (x *peopleEnv) prove(req *provav1.CreateProofRequest) *provav1.Proof {
	x.t.Helper()
	if req.App == "" {
		req.App = x.app.GetName()
	}
	if req.Title == "" {
		req.Title = "Checkout"
	}
	if req.Status == provav1.ProofStatus_PROOF_STATUS_UNSPECIFIED {
		req.Status = provav1.ProofStatus_PROOF_STATUS_PASSED
	}
	res, err := x.builder.CreateProof(context.Background(), connect.NewRequest(req))
	if err != nil {
		x.t.Fatal(err)
	}
	return res.Msg.GetProof()
}

func (x *peopleEnv) review(name, id string, v provav1.ReviewVerdict) *provav1.Proof {
	x.t.Helper()
	res, err := x.by(name).ReviewProof(context.Background(), connect.NewRequest(&provav1.ReviewProofRequest{Id: id, Verdict: v}))
	if err != nil {
		x.t.Fatalf("%s: %v", name, err)
	}
	return res.Msg.GetProof()
}

func (x *peopleEnv) get(id string) *provav1.Proof {
	x.t.Helper()
	res, err := x.builder.GetProof(context.Background(), connect.NewRequest(&provav1.GetProofRequest{Id: id}))
	if err != nil {
		x.t.Fatal(err)
	}
	return res.Msg.GetProof()
}

func (x *peopleEnv) setPeople(rule string, people ...*provav1.ApplicationPerson) error {
	_, err := x.personApps("a.test", x.people["Bob"]).SetApplicationPeople(context.Background(),
		connect.NewRequest(&provav1.SetApplicationPeopleRequest{Id: x.app.GetId(), People: people, ReviewRule: rule}))
	return err
}

func (x *peopleEnv) owner(name string) *provav1.ApplicationPerson {
	return &provav1.ApplicationPerson{UserId: x.people[name].id.String(), Owner: true}
}

func (x *peopleEnv) reviewer(name string) *provav1.ApplicationPerson {
	return &provav1.ApplicationPerson{UserId: x.people[name].id.String(), Reviewer: true}
}

// waiting is who a proof waits for, by first name, checked against each person's own list,
// count and proof page: all must tell the same story.
func (x *peopleEnv) waiting(id string, want ...string) {
	x.t.Helper()
	ctx := context.Background()
	var got []string
	for _, r := range x.get(id).GetReviewers() {
		if r.GetWaiting() {
			got = append(got, strings.Fields(r.GetReviewer().GetDisplayName())[0])
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		x.t.Errorf("waiting for %v, want %v", got, want)
	}
	for name := range x.people {
		res, err := x.by(name).ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{WaitingForMe: true, PageSize: 100}))
		if err != nil {
			x.t.Fatal(err)
		}
		listed := slices.ContainsFunc(res.Msg.GetProofs(), func(p *provav1.Proof) bool { return p.GetId() == id })
		if listed != slices.Contains(want, name) {
			x.t.Errorf("%s: in the waiting list %v, want %v", name, listed, !listed)
		}
		for _, p := range res.Msg.GetProofs() {
			if !p.GetWaitingForMe() {
				x.t.Errorf("%s: %s is listed as waiting but does not say so", name, p.GetTitle())
			}
		}
		if n := int(res.Msg.GetCounts().GetWaitingForMe()); n != len(res.Msg.GetProofs()) {
			x.t.Errorf("%s: count %d, %d listed", name, n, len(res.Msg.GetProofs()))
		}
		apps, err := x.personApps("a.test", x.people[name]).ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{}))
		if err != nil {
			x.t.Fatal(err)
		}
		n := 0
		for _, a := range apps.Msg.GetApplications() {
			n += int(a.GetWaitingForMeCount())
		}
		if n != len(res.Msg.GetProofs()) {
			x.t.Errorf("%s: applications count %d, %d listed", name, n, len(res.Msg.GetProofs()))
		}
	}
}

func (x *peopleEnv) verdict(id string, want provav1.ReviewVerdict) {
	x.t.Helper()
	if got := x.get(id).GetReview().GetVerdict(); got != want {
		x.t.Errorf("verdict %s, want %s", got, want)
	}
}

var peopleRoles = map[string]string{"Ana": store.TeamReviewer, "Bob": store.RoleMember, "Carl": store.RoleMember, "Vera": store.TeamViewer}

// TestApplicationPeople: an application's reviewers are asked on every proof, its owners when
// it has none; one approval is enough unless the application wants all (ADR 0056).
func TestApplicationPeople(t *testing.T) {
	x := newPeopleEnv(t, setup(t), peopleRoles)
	ctx := context.Background()

	// Nobody named: as before, one approval from anyone decides.
	p := x.prove(&provav1.CreateProofRequest{Title: "Before"})
	x.waiting(p.GetId())
	x.review("Carl", p.GetId(), vApprove)
	x.verdict(p.GetId(), vApprove)

	// Naming an owner covers proofs that already wait.
	p = x.prove(&provav1.CreateProofRequest{})
	if err := x.setPeople("", x.owner("Ana")); err != nil {
		t.Fatal(err)
	}
	x.waiting(p.GetId(), "Ana")
	// With a reviewer, the owner is no longer asked.
	if err := x.setPeople("", x.owner("Ana"), x.reviewer("Bob"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	x.waiting(p.GetId(), "Bob", "Carl")

	// Someone not asked does not settle it; then one reviewer is enough.
	if got := x.review("Ana", p.GetId(), vApprove); got.GetReview() != nil {
		t.Fatalf("settled by someone who was not asked: %v", got.GetReview())
	}
	x.waiting(p.GetId(), "Bob", "Carl")
	x.review("Carl", p.GetId(), vApprove)
	x.verdict(p.GetId(), vApprove)
	x.waiting(p.GetId())
	// The settled proof keeps who reviewed it, not who did not have to.
	if n := len(x.get(p.GetId()).GetReviewers()); n != 2 {
		t.Errorf("%d reviewers on the settled proof, want Ana and Carl", n)
	}

	// The rule "all".
	if err := x.setPeople(store.ReviewRuleAll, x.reviewer("Bob"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	p = x.prove(&provav1.CreateProofRequest{})
	x.review("Carl", p.GetId(), vApprove)
	x.verdict(p.GetId(), vNone)
	x.waiting(p.GetId(), "Bob")
	// Back to one: Carl's approval is enough, so the proof is approved.
	if err := x.setPeople(store.ReviewRuleOne, x.reviewer("Bob"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	x.verdict(p.GetId(), vApprove)

	// Drafts and replaced proofs wait for nobody.
	draft := x.prove(&provav1.CreateProofRequest{Status: provav1.ProofStatus_PROOF_STATUS_DRAFT})
	x.waiting(draft.GetId())
	if _, err := x.builder.SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: draft.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_PASSED})); err != nil {
		t.Fatal(err)
	}
	x.waiting(draft.GetId(), "Bob", "Carl")
	newer := x.prove(&provav1.CreateProofRequest{Supersedes: draft.GetId()})
	x.waiting(draft.GetId())
	x.waiting(newer.GetId(), "Bob", "Carl")

	// Who may be named, and by whom.
	if err := x.setPeople("", x.reviewer("Vera")); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "viewer in this team") {
		t.Errorf("a viewer as reviewer: %v", err)
	}
	if err := x.setPeople("some", x.reviewer("Bob")); code(err) != connect.CodeInvalidArgument {
		t.Errorf("unknown rule: %v", err)
	}
	if err := x.setPeople("", x.reviewer("Bob"), x.owner("Bob")); code(err) != connect.CodeInvalidArgument {
		t.Errorf("twice: %v", err)
	}
	other := x.join(t, x.orgB, store.RoleOwner)
	if err := x.setPeople("", &provav1.ApplicationPerson{UserId: other.id.String(), Owner: true}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("someone from another team: %v", err)
	}
	if _, err := x.personApps("b.test", other).SetApplicationPeople(ctx, connect.NewRequest(&provav1.SetApplicationPeopleRequest{Id: x.app.GetId()})); code(err) != connect.CodeNotFound {
		t.Errorf("another team's application: %v", err)
	}
	if _, err := x.agentApps("a.test", x.people["Bob"].agent).SetApplicationPeople(ctx, connect.NewRequest(&provav1.SetApplicationPeopleRequest{Id: x.app.GetId()})); code(err) != connect.CodePermissionDenied {
		t.Errorf("an agent sets people: %v", err)
	}

	// Agents see names, never e-mail addresses.
	got, err := x.agentApps("a.test", x.people["Bob"].agent).ListReviewers(ctx, connect.NewRequest(&provav1.ListReviewersRequest{Application: x.app.GetName()}))
	if err != nil {
		t.Fatal(err)
	}
	if s := got.Msg.String(); strings.Contains(s, "@example.com") || !strings.Contains(s, "Ana") {
		t.Errorf("reviewers for an agent: %s", s)
	}

	// Someone who leaves is no longer waited for, and their absence settles what they held.
	if err := x.setPeople(store.ReviewRuleAll, x.reviewer("Bob"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	x.review("Bob", newer.GetId(), vApprove)
	x.waiting(newer.GetId(), "Carl")
	admin := x.join(t, x.orgA, store.RoleOwner)
	if _, err := x.personAccess("a.test", admin).SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: x.people["Carl"].id.String(), Role: store.TeamViewer})); err != nil {
		t.Fatal(err)
	}
	x.verdict(newer.GetId(), vApprove)
}

// TestRequestReview: people asked by name must each approve, whoever asks and whichever
// version of the proof it is (ADR 0056).
func TestRequestReview(t *testing.T) {
	x := newPeopleEnv(t, setup(t), peopleRoles)
	ctx := context.Background()
	ask := func(c provav1connect.ProofServiceClient, id string, names ...string) error {
		_, err := c.RequestReview(ctx, connect.NewRequest(&provav1.RequestReviewRequest{Id: id, Reviewers: names}))
		return err
	}
	remove := func(c provav1connect.ProofServiceClient, id, name string) error {
		_, err := c.RequestReview(ctx, connect.NewRequest(&provav1.RequestReviewRequest{Id: id, Remove: []string{x.people[name].id.String()}}))
		return err
	}

	// An agent asks by first name when it creates the proof, and "me" is its person.
	p := x.prove(&provav1.CreateProofRequest{Reviewers: []string{"ana", "me"}})
	x.waiting(p.GetId(), "Ana", "Bob")
	if r := p.GetReviewers()[0]; r.GetSource() != "asked" || !strings.HasPrefix(r.GetAskedBy().GetDisplayName(), "Claude") {
		t.Errorf("asked by: %v", r)
	}
	x.review("Ana", p.GetId(), vApprove)
	x.verdict(p.GetId(), vNone)
	x.waiting(p.GetId(), "Bob")

	// Ana approved what she saw: the proof is locked.
	if _, err := x.builder.UpdateProof(ctx, connect.NewRequest(&provav1.UpdateProofRequest{Id: p.GetId(), Title: "Other"})); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "approved by Ana") {
		t.Errorf("update after an approval: %v", err)
	}
	// She takes it back: open again.
	x.review("Ana", p.GetId(), vNone)
	x.waiting(p.GetId(), "Ana", "Bob")
	if _, err := x.builder.UpdateProof(ctx, connect.NewRequest(&provav1.UpdateProofRequest{Id: p.GetId(), Title: "Other"})); err != nil {
		t.Errorf("update after taking it back: %v", err)
	}
	x.review("Ana", p.GetId(), vApprove)
	x.review("Bob", p.GetId(), vApprove)
	x.verdict(p.GetId(), vApprove)
	if f := x.get(p.GetId()).GetFolder(); f != provav1.ProofFolder_PROOF_FOLDER_CLOSED && f != provav1.ProofFolder_PROOF_FOLDER_ARCHIVED && f != provav1.ProofFolder_PROOF_FOLDER_MERGED {
		t.Errorf("approved proof of an application without a repository is in %s", f)
	}
	// Bob undoes the verdict: Ana's approval stays.
	x.review("Bob", p.GetId(), vNone)
	x.waiting(p.GetId(), "Bob")

	// One voice sends it back; an approval over that waits for the others again.
	x.review("Carl", p.GetId(), vChanges)
	x.verdict(p.GetId(), vChanges)
	x.waiting(p.GetId())
	if err := ask(x.by("Bob"), p.GetId(), "Carl"); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("asking on a reviewed proof: %v", err)
	}
	x.review("Carl", p.GetId(), vApprove)
	x.verdict(p.GetId(), vNone)
	x.waiting(p.GetId(), "Bob")
	x.review("Carl", p.GetId(), vChanges)

	// The next version asks the same people by name; approvals do not carry over.
	v2 := x.prove(&provav1.CreateProofRequest{Supersedes: p.GetId()})
	x.waiting(v2.GetId(), "Ana", "Bob")
	if err := ask(x.by("Bob"), p.GetId(), "Carl"); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("asking on a replaced proof: %v", err)
	}

	// Only people take someone off, and that settles a proof nobody else is needed for.
	x.review("Ana", v2.GetId(), vApprove)
	if err := remove(x.builder, v2.GetId(), "Bob"); code(err) != connect.CodePermissionDenied {
		t.Errorf("an agent removes a reviewer: %v", err)
	}
	if err := remove(x.by("Carl"), v2.GetId(), "Bob"); err != nil {
		t.Fatal(err)
	}
	got := x.get(v2.GetId())
	if got.GetReview().GetVerdict() != vApprove || !strings.HasPrefix(got.GetReview().GetReviewer().GetDisplayName(), "Ana") {
		t.Errorf("after taking Bob off: %v", got.GetReview())
	}

	// Taking an application reviewer off one proof carries over to its next version.
	if err := x.setPeople("", x.reviewer("Carl"), x.reviewer("Ana")); err != nil {
		t.Fatal(err)
	}
	a := x.prove(&provav1.CreateProofRequest{})
	if err := remove(x.by("Bob"), a.GetId(), "Carl"); err != nil {
		t.Fatal(err)
	}
	x.waiting(a.GetId(), "Ana")
	x.waiting(x.prove(&provav1.CreateProofRequest{Supersedes: a.GetId()}).GetId(), "Ana")

	// Names nobody has, viewers and outsiders: refused with who can, and nothing is created.
	before, err := x.by("Bob").ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{PageSize: 100}))
	if err != nil {
		t.Fatal(err)
	}
	outsider := x.join(t, x.orgB, store.RoleOwner)
	for name, want := range map[string]string{"Zoe": "nobody in this team is called", "Vera": "viewer in this team", outsider.email: "nobody in this team", outsider.id.String(): "nobody in this team"} {
		_, err := x.builder.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", App: "New" + x.suffix, Reviewers: []string{name}}))
		if code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "Carl") || strings.Contains(err.Error(), "@example.com. ") {
			t.Errorf("reviewer %q: %v", name, err)
		}
	}
	after, err := x.by("Bob").ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{PageSize: 100}))
	if err != nil || len(after.Msg.GetProofs()) != len(before.Msg.GetProofs()) {
		t.Errorf("a refused reviewer left a proof behind: %v", err)
	}
	if _, err := x.personApps("a.test", x.people["Bob"]).GetApplication(ctx, connect.NewRequest(&provav1.GetApplicationRequest{Application: "New" + x.suffix})); code(err) != connect.CodeNotFound {
		t.Errorf("a refused reviewer left an application behind: %v", err)
	}
	// Two people with the name: the id decides.
	ana2 := x.join(t, x.orgA, store.RoleMember)
	if _, err := x.st.PG.Exec(ctx, `UPDATE users SET name = 'Ana Two' WHERE id = $1`, ana2.id); err != nil {
		t.Fatal(err)
	}
	b := x.prove(&provav1.CreateProofRequest{App: "Other" + x.suffix})
	if err := ask(x.builder, b.GetId(), "Ana"); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), ana2.id.String()) {
		t.Errorf("ambiguous name: %v", err)
	}
	if err := ask(x.builder, b.GetId(), x.people["Ana"].id.String()); err != nil {
		t.Error(err)
	}
	x.waiting(b.GetId(), "Ana")
	if err := ask(e2(x, outsider), b.GetId(), "me"); code(err) != connect.CodeNotFound {
		t.Errorf("another team asks: %v", err)
	}
}

func e2(x *peopleEnv, p *person) provav1connect.ProofServiceClient {
	return x.personProofs("b.test", p)
}

// TestReviewersOfARestrictedApp: only its editors and team admins are asked.
func TestReviewersOfARestrictedApp(t *testing.T) {
	x := newPeopleEnv(t, setup(t), peopleRoles)
	ctx := context.Background()
	if err := x.setPeople("", x.reviewer("Ana"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	p := x.prove(&provav1.CreateProofRequest{})
	access := func(members ...*provav1.ApplicationMember) {
		t.Helper()
		if _, err := x.personApps("a.test", x.people["Bob"]).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: x.app.GetId(), Restricted: true, Members: members})); err != nil {
			t.Fatal(err)
		}
	}
	ana := x.people["Ana"].id.String()
	access(&provav1.ApplicationMember{UserId: ana, Role: store.AppViewer})
	x.waiting(p.GetId())
	access(&provav1.ApplicationMember{UserId: ana, Role: store.AppEditor})
	x.waiting(p.GetId(), "Ana")
	_, err := x.by("Bob").RequestReview(ctx, connect.NewRequest(&provav1.RequestReviewRequest{Id: p.GetId(), Reviewers: []string{"Carl"}}))
	if code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "no access to this application") {
		t.Errorf("asking someone without access: %v", err)
	}
	if _, err := x.personApps("a.test", x.people["Carl"]).ListReviewers(ctx, connect.NewRequest(&provav1.ListReviewersRequest{Application: x.app.GetId()})); code(err) != connect.CodeNotFound {
		t.Errorf("reviewers of an application Carl cannot see: %v", err)
	}
}

// TestPeopleAndAgentReviewers: a reviewer agent's approval, alone or through lanes, does not
// stand in for the people asked, but it can send a proof back (ADR 0056).
func TestPeopleAndAgentReviewers(t *testing.T) {
	x := newPeopleEnv(t, setup(t), peopleRoles)
	ctx := context.Background()
	tok, ag := x.mintAgent(t, x.orgA, x.people["Bob"].id, "Codex", "reviewer")
	agent := x.proofs("a.test", tok)
	review := func(id, lane string, v provav1.ReviewVerdict) error {
		_, err := agent.ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: id, LaneId: lane, Verdict: v, Note: "n"}))
		return err
	}
	p := x.prove(&provav1.CreateProofRequest{Reviewers: []string{"Ana"}})
	if err := review(p.GetId(), "", vApprove); err != nil {
		t.Fatal(err)
	}
	x.verdict(p.GetId(), vNone)
	x.waiting(p.GetId(), "Ana")
	if err := review(p.GetId(), "", vApprove); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "waits for Ana") {
		t.Errorf("the agent again: %v", err)
	}
	x.review("Ana", p.GetId(), vApprove)
	x.verdict(p.GetId(), vApprove)

	p = x.prove(&provav1.CreateProofRequest{Reviewers: []string{"Ana"}})
	if err := review(p.GetId(), "", vChanges); err != nil {
		t.Fatal(err)
	}
	x.verdict(p.GetId(), vChanges)

	// Lanes: all approved, and still waiting for Ana.
	saved, err := x.personLanes("a.test", x.people["Bob"]).SaveReviewLane(ctx, connect.NewRequest(&provav1.SaveReviewLaneRequest{Lane: &provav1.ReviewLane{
		ApplicationId: x.app.GetId(), Name: "Design", Instructions: "Look at it", Required: true, SignOff: "any", ReviewerIds: []string{ag.ID.String()}}}))
	if err != nil {
		t.Fatal(err)
	}
	lane := saved.Msg.GetLane().GetId()
	p = x.prove(&provav1.CreateProofRequest{Reviewers: []string{"Ana"}})
	if err := review(p.GetId(), lane, vApprove); err != nil {
		t.Fatal(err)
	}
	x.verdict(p.GetId(), vNone)
	x.waiting(p.GetId(), "Ana")
	// Taking her off leaves the lanes to decide.
	if _, err := x.by("Bob").RequestReview(ctx, connect.NewRequest(&provav1.RequestReviewRequest{Id: p.GetId(), Remove: []string{x.people["Ana"].id.String()}})); err != nil {
		t.Fatal(err)
	}
	if got := x.get(p.GetId()).GetReview(); got.GetVerdict() != vApprove || !strings.HasPrefix(got.GetReviewer().GetDisplayName(), "Codex") {
		t.Errorf("after taking Ana off: %v", got)
	}

	// A person approving in a lane has reviewed the proof; clearing it takes that back.
	p = x.prove(&provav1.CreateProofRequest{Reviewers: []string{"Ana", "Carl"}})
	inLane := func(name string, v provav1.ReviewVerdict) {
		t.Helper()
		if _, err := x.by(name).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: p.GetId(), LaneId: lane, Verdict: v})); err != nil {
			t.Fatal(err)
		}
	}
	inLane("Ana", vApprove)
	x.waiting(p.GetId(), "Carl")
	inLane("Ana", vNone)
	x.waiting(p.GetId(), "Ana", "Carl")
	inLane("Ana", vApprove)
	inLane("Carl", vApprove)
	x.verdict(p.GetId(), vApprove)
}

// TestSlackNamesReviewers: the messages in an application's channels say who a proof waits
// for, and mention the people Slack knows (ADR 0056).
func TestSlackNamesReviewers(t *testing.T) {
	f := newFakeSlack(t)
	app := slack.New("123.456", "slack-secret", "")
	app.WebURL, app.APIURL = f.srv.URL, f.srv.URL+"/api"
	x := newPeopleEnv(t, setup(t, func(o *api.Options) { o.Slack = app }), peopleRoles)
	ctx := context.Background()
	sealed, err := app.Seal("xoxb-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.st.SaveSlackWorkspace(ctx, store.SlackWorkspace{OrgID: x.orgA, TeamID: "T123", TeamName: "Acme", BotToken: sealed}); err != nil {
		t.Fatal(err)
	}
	for ch, events := range map[string][]string{"C1": {"proofs", "reviews"}, "C2": {"reviews"}, "C3": {"comments"}} {
		if _, err := x.st.AddSlackSubscription(ctx, store.SlackSubscription{OrgID: x.orgA, AppID: uuid.MustParse(x.app.GetId()), ChannelID: ch, ChannelName: ch, Events: events}); err != nil {
			t.Fatal(err)
		}
	}
	f.users[x.people["Ana"].email] = "UANA"
	w := worker.New(worker.Options{Store: x.st, Slack: app, PublicURL: "http://a.test"})

	// Created and finished within a minute: the new-proof message names them, and only the
	// channel without it gets the request.
	p := x.prove(&provav1.CreateProofRequest{Status: provav1.ProofStatus_PROOF_STATUS_DRAFT, Reviewers: []string{"Ana", "Carl"}})
	if _, err := x.builder.SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: p.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_PASSED})); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	if err := x.st.PG.QueryRow(ctx, `SELECT payload FROM jobs WHERE kind = $1 AND key = $2`, store.JobSlackEvent, "request:"+p.GetId()).Scan(&payload); err != nil {
		t.Fatalf("no request queued: %v", err)
	}
	var ev store.SlackEvent
	if err := json.Unmarshal(payload, &ev); err != nil || !ev.Fresh {
		t.Fatalf("request event: %s %v", payload, err)
	}
	deliver(t, x.env, w, x.orgA, store.SlackEventProof, p.GetId())
	raw, _ := json.Marshal(f.take())
	if s := string(raw); !strings.Contains(s, `Waiting for \u003c@UANA\u003e and *Carl `) || strings.Contains(s, `"channel":"C2"`) {
		t.Errorf("new proof: %s", s)
	}
	for _, fresh := range []bool{true, false} {
		ev.Fresh = fresh
		b, _ := json.Marshal(ev)
		if err := w.Handle(ctx, store.Job{Kind: store.JobSlackEvent, Payload: b}); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := x.st.PG.QueryRow(ctx, `WITH d AS (DELETE FROM jobs WHERE kind = $1 AND key LIKE $2 RETURNING 1) SELECT count(*) FROM d`, store.JobSlackPost, "request:"+p.GetId()+":%").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{true: 1, false: 2}[fresh]; n != want {
			t.Errorf("request with fresh %v goes to %d channels, want %d", fresh, n, want)
		}
	}
	// Reviewed by the time it would go out: nothing is sent.
	x.review("Ana", p.GetId(), vApprove)
	x.review("Carl", p.GetId(), vApprove)
	deliver(t, x.env, w, x.orgA, store.SlackEventRequest, p.GetId())
	if posts := f.take(); len(posts) != 0 {
		t.Errorf("request after the review: %v", fmt.Sprint(posts))
	}
}

// When one reviewer of several is enough, any_of says so; it does not when all must approve,
// or when one of them was asked by name and so must approve.
func TestAnyReviewerIsEnough(t *testing.T) {
	x := newPeopleEnv(t, setup(t), peopleRoles)
	anyOf := func(id string) (n int) {
		t.Helper()
		res, err := x.builder.GetProof(context.Background(), connect.NewRequest(&provav1.GetProofRequest{Id: id}))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Msg.GetProof().GetReviewers() {
			if r.GetAnyOf() {
				n++
			}
		}
		return n
	}
	if err := x.setPeople(store.ReviewRuleOne, x.reviewer("Ana"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	p := x.prove(&provav1.CreateProofRequest{})
	if n := anyOf(p.GetId()); n != 2 {
		t.Errorf("one of two reviewers: any_of on %d, want 2", n)
	}
	asked := x.prove(&provav1.CreateProofRequest{Reviewers: []string{"Ana"}})
	if n := anyOf(asked.GetId()); n != 0 {
		t.Errorf("a reviewer asked by name: any_of on %d, want 0", n)
	}
	// Ana is one of the application's reviewers, so Carl is not needed as well.
	res, err := x.by("Carl").ListProofs(context.Background(), connect.NewRequest(&provav1.ListProofsRequest{WaitingForMe: true}))
	if err != nil {
		t.Fatal(err)
	}
	if ps := res.Msg.GetProofs(); len(ps) != 1 || ps[0].GetId() != p.GetId() {
		t.Errorf("waiting for Carl: %d proofs, want only the one nobody was asked for by name", len(ps))
	}
	done, err := x.by("Ana").ReviewProof(context.Background(), connect.NewRequest(&provav1.ReviewProofRequest{Id: asked.GetId(), Verdict: vApprove}))
	if err != nil {
		t.Fatal(err)
	}
	if got := done.Msg.GetProof(); got.GetReview().GetVerdict() != vApprove || len(got.GetReviewers()) != 1 {
		t.Errorf("after Ana: review %v, reviewers %v", got.GetReview(), got.GetReviewers())
	}
	if err := x.setPeople(store.ReviewRuleAll, x.reviewer("Ana"), x.reviewer("Carl")); err != nil {
		t.Fatal(err)
	}
	if n := anyOf(p.GetId()); n != 0 {
		t.Errorf("all reviewers: any_of on %d, want 0", n)
	}
}
