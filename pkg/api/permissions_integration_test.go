package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// lowestRole is the lowest team role that may call each RPC method (ADR 0052). Written out
// here on purpose, apart from the code's own table: a method missing here, or one whose
// permission changes, fails TestEveryMethodAgainstEveryRole.
var lowestRole = map[string]string{
	"GetMe": store.TeamViewer,

	"GetEventSettings": store.TeamViewer, "PollEvents": store.TeamViewer, "SubscribeEvents": store.TeamViewer, "UnsubscribeEvents": store.TeamViewer,
	"SetEventSettings": store.RoleOwner,

	"GetProof": store.TeamViewer, "GetDeletedProof": store.TeamViewer, "ListProofs": store.TeamViewer, "SetProofsViewed": store.TeamViewer,
	"GetEvidence": store.TeamViewer, "GetUpload": store.TeamViewer,
	"ListRepositories": store.TeamViewer, "ListApps": store.TeamViewer, "GetPullRequest": store.TeamViewer, "ListPullRequests": store.TeamViewer,
	"GetGitHubApp": store.TeamViewer, "GetPullRequestWorkflow": store.TeamViewer, "ListPullRequestWorkflows": store.TeamViewer,
	"ListApplications": store.TeamViewer, "GetApplication": store.TeamViewer, "GetUsage": store.TeamViewer,
	"ListReviewLanes": store.TeamViewer, "GetReviewLane": store.TeamViewer, "ListReviewers": store.TeamViewer,
	"ListComments": store.TeamViewer, "AddComment": store.TeamViewer, "ResolveComment": store.TeamViewer, "EditComment": store.TeamViewer, "DeleteComment": store.TeamViewer,
	"ListMembers": store.TeamViewer, "RemoveMember": store.TeamViewer,
	"ListAgents": store.TeamViewer, "ListApiTokens": store.TeamViewer, "ListTrustPolicies": store.TeamViewer, "ListTrustedIssuers": store.TeamViewer,
	"GetMonitoring": store.TeamViewer, "GetSlackSettings": store.TeamViewer, "UpdateSlackSubscription": store.TeamViewer, "RemoveSlackSubscription": store.TeamViewer,
	"GetSetupPrompt": store.TeamViewer, "CreateAgent": store.TeamViewer, "RotateAgentToken": store.TeamViewer, "RevokeAgent": store.TeamViewer,
	"SetAgentRoles": store.TeamViewer, "CreateApiToken": store.TeamViewer, "RevokeApiToken": store.TeamViewer,

	"ReviewProof": store.TeamReviewer, "CloseProof": store.TeamReviewer, "PostHandoff": store.TeamReviewer, "RequestReview": store.TeamReviewer,
	"SetRegressionCheck": store.TeamReviewer, "RecordRegressionResults": store.RoleMember, "ListRegressionChecks": store.TeamViewer,

	"CreateProof": store.RoleMember, "UpdateProof": store.RoleMember, "SetProofStatus": store.RoleMember, "DeleteProof": store.RoleMember,
	"RestoreProof": store.RoleMember, "MoveProofs": store.RoleMember, "LinkPullRequest": store.RoleMember, "UnlinkPullRequest": store.RoleMember,
	"AddEvidence": store.RoleMember, "CreateUpload": store.RoleMember, "SetVideoMarkers": store.RoleMember, "SetVideoCaptions": store.RoleMember, "DeleteEvidence": store.RoleMember,
	"ConnectRepository": store.RoleMember,
	"CreateApplication": store.RoleMember, "UpdateApplication": store.RoleMember, "DeleteApplication": store.RoleMember, "MergeApplication": store.RoleMember,
	"SetRepositoryApplication": store.RoleMember, "SetApplicationAccess": store.RoleMember, "SetApplicationPeople": store.RoleMember, "SetPullRequestWorkflow": store.RoleMember,
	"SaveReviewLane": store.RoleMember, "DeleteReviewLane": store.RoleMember, "PreviewExpert": store.RoleMember, "InstallExpert": store.RoleMember,
	"ListSlackChannels": store.RoleMember, "AddSlackSubscription": store.RoleMember,

	"CreateTrustPolicy": store.RoleOwner, "DeleteTrustPolicy": store.RoleOwner,
	"SavePullRequestWorkflow": store.RoleOwner, "DeletePullRequestWorkflow": store.RoleOwner,
	"CreateInvitation": store.RoleOwner, "RevokeInvitation": store.RoleOwner, "SetMemberRole": store.RoleOwner,
	"UpdateTeam": store.RoleOwner, "GetJoinLink": store.RoleOwner, "SetJoinLink": store.RoleOwner,
	"AddTrustedIssuer": store.RoleOwner, "RemoveTrustedIssuer": store.RoleOwner,
	"SetMonitoring": store.RoleOwner, "DisconnectMonitoring": store.RoleOwner, "DisconnectSlack": store.RoleOwner,
}

// deniedByRole matches the interceptor's refusal, not a handler's own.
const deniedByRole = "your role in this team ("

func TestEveryMethodAgainstEveryRole(t *testing.T) {
	e := setup(t)
	clients := map[string]*http.Client{}
	for _, role := range store.TeamRoles {
		clients[role] = e.asPerson("a.test", e.join(t, e.orgA, role))
	}
	seen := map[string]bool{}
	protoregistry.GlobalFiles.RangeFilesByPackage("prova.v1", func(f protoreflect.FileDescriptor) bool {
		for i := range f.Services().Len() {
			svc := f.Services().Get(i)
			for j := range svc.Methods().Len() {
				method := string(svc.Methods().Get(j).Name())
				seen[method] = true
				lowest, ok := lowestRole[method]
				if !ok {
					t.Errorf("%s has no role here: decide who may call it, in permissionOf and in lowestRole", method)
					continue
				}
				for rank, role := range store.TeamRoles {
					// An empty request: what matters is whether the role gets past the interceptor.
					res, err := clients[role].Post(e.srv.URL+"/api/"+string(svc.FullName())+"/"+method, "application/json", strings.NewReader("{}"))
					if err != nil {
						t.Fatal(err)
					}
					raw, _ := io.ReadAll(res.Body)
					_ = res.Body.Close()
					var body struct{ Code, Message string }
					_ = json.Unmarshal(raw, &body)
					denied := body.Code == "permission_denied" && strings.HasPrefix(body.Message, deniedByRole)
					if want := rank < slices.Index(store.TeamRoles, lowest); denied != want {
						t.Errorf("%s as %s: denied %v, want %v (%d %s)", method, role, denied, want, res.StatusCode, raw)
					}
				}
			}
		}
		return true
	})
	for m := range lowestRole {
		if !seen[m] {
			t.Errorf("%s is not an RPC method any more", m)
		}
	}
	if len(seen) < 70 {
		t.Fatalf("only %d methods found", len(seen))
	}
}

func createProofAs(c interface {
	CreateProof(context.Context, *connect.Request[provav1.CreateProofRequest]) (*connect.Response[provav1.CreateProofResponse], error)
}) error {
	_, err := c.CreateProof(context.Background(), connect.NewRequest(&provav1.CreateProofRequest{Title: "Checkout"}))
	return err
}

// Agents and API tokens never do more than their person, and follow a change of role at once.
func TestCredentialsFollowThePersonsRole(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	owner := e.personAccess("a.test", e.join(t, e.orgA, store.RoleOwner))
	vic := e.join(t, e.orgA, store.TeamViewer)
	bothTok, _ := e.mintAgent(t, e.orgA, vic.id, "Codex", "builder", "reviewer")
	p := e.createProof(t, "a.test", e.agentA, "acme/perm"+e.suffix)
	review := func(tok string) error {
		_, err := e.proofs("a.test", tok).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: p.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED}))
		return err
	}
	check := func(role string, publish, reviews bool) {
		t.Helper()
		for name, c := range map[string]interface {
			CreateProof(context.Context, *connect.Request[provav1.CreateProofRequest]) (*connect.Response[provav1.CreateProofResponse], error)
			GetProof(context.Context, *connect.Request[provav1.GetProofRequest]) (*connect.Response[provav1.GetProofResponse], error)
		}{"web": e.personProofs("a.test", vic), "MCP client": e.proofs("a.test", vic.agent), "API token": e.proofs("a.test", vic.apiTok)} {
			if err := createProofAs(c); (err == nil) != publish || (err != nil && code(err) != connect.CodePermissionDenied) {
				t.Errorf("%s of a %s creating a proof: %v", name, role, err)
			}
			if _, err := c.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()})); err != nil {
				t.Errorf("%s of a %s reading: %v", name, role, err)
			}
		}
		if err := review(bothTok); (code(err) == connect.CodePermissionDenied) == reviews {
			t.Errorf("reviewer client of a %s reviewing: %v", role, err)
		}
	}
	set := func(role string) {
		t.Helper()
		if _, err := owner.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: vic.id.String(), Role: role})); err != nil {
			t.Fatal(err)
		}
	}
	check("viewer", false, false)
	set("member")
	check("member", true, true)
	set("reviewer")
	check("reviewer", false, true)
	set("viewer")
	check("viewer", false, false)

	me, err := e.personAccess("a.test", vic).GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || !slices.Equal(me.Msg.GetPermissions(), []string{"read", "comment", "clients"}) || me.Msg.GetRole() != "viewer" {
		t.Fatalf("GetMe: %v %v", me, err)
	}
	// Credentials without a person keep working as before.
	if err := createProofAs(e.proofs("a.test", e.agentA)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.SetMemberRole(ctx, connect.NewRequest(&provav1.SetMemberRoleRequest{UserId: vic.id.String(), Role: "boss"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown role: %v", err)
	}
	inv, err := owner.CreateInvitation(ctx, connect.NewRequest(&provav1.CreateInvitationRequest{Email: "r" + e.suffix + "@example.com", Role: "reviewer"}))
	if err != nil || inv.Msg.GetInvitation().GetRole() != "reviewer" {
		t.Fatalf("inviting a reviewer: %v %v", inv, err)
	}
}

// People manage their own MCP clients and API tokens; only team admins manage others'.
func TestOnlyAdminsManageOthersCredentials(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	admin, alice, bob := e.join(t, e.orgA, store.RoleOwner), e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	_, adminAgent := e.mintAgent(t, e.orgA, admin.id, "Admin's", "builder")
	_, aliceAgent := e.mintAgent(t, e.orgA, alice.id, "Alice's", "builder")
	rotate := func(p *person, id string) (string, error) {
		res, err := e.personAccess("a.test", p).RotateAgentToken(ctx, connect.NewRequest(&provav1.RotateAgentTokenRequest{Id: id}))
		if err != nil {
			return "", err
		}
		return res.Msg.GetToken(), nil
	}
	revoke := func(p *person, id string) error {
		_, err := e.personAccess("a.test", p).RevokeAgent(ctx, connect.NewRequest(&provav1.RevokeAgentRequest{Id: id}))
		return err
	}
	for _, id := range []string{adminAgent.ID.String(), aliceAgent.ID.String()} {
		if _, err := rotate(bob, id); code(err) != connect.CodePermissionDenied {
			t.Errorf("a member rotating someone else's token: %v", err)
		}
		if err := revoke(bob, id); code(err) != connect.CodePermissionDenied {
			t.Errorf("a member revoking someone else's client: %v", err)
		}
	}
	tok, err := rotate(alice, aliceAgent.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if err := createProofAs(e.proofs("a.test", tok)); err != nil {
		t.Fatalf("the new token: %v", err)
	}
	if _, err := rotate(admin, aliceAgent.ID.String()); err != nil {
		t.Fatalf("an admin rotating: %v", err)
	}
	if err := revoke(alice, aliceAgent.ID.String()); err != nil {
		t.Fatal(err)
	}

	mine, err := e.personAccess("a.test", alice).CreateApiToken(ctx, connect.NewRequest(&provav1.CreateApiTokenRequest{Name: "mine"}))
	if err != nil {
		t.Fatal(err)
	}
	revokeToken := func(p *person) error {
		_, err := e.personAccess("a.test", p).RevokeApiToken(ctx, connect.NewRequest(&provav1.RevokeApiTokenRequest{Id: mine.Msg.GetApiToken().GetId()}))
		return err
	}
	if err := revokeToken(bob); code(err) != connect.CodePermissionDenied {
		t.Errorf("a member revoking someone else's API token: %v", err)
	}
	if err := revokeToken(alice); err != nil {
		t.Fatal(err)
	}
	if err := revokeToken(admin); code(err) != connect.CodeNotFound {
		t.Errorf("revoking twice: %v", err)
	}
}

// Viewers comment, and change only what they wrote; reviewers settle threads and review.
func TestViewersAndReviewersOnAProof(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	vic, rita, ana := e.join(t, e.orgA, store.TeamViewer), e.join(t, e.orgA, store.TeamReviewer), e.join(t, e.orgA, store.RoleMember)
	p := e.createProof(t, "a.test", ana.agent, "acme/seen"+e.suffix)
	comment := func(who *person) *provav1.Comment {
		t.Helper()
		res, err := e.personComments("a.test", who).AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: p.GetId(), Body: "Look here"}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetComment()
	}
	resolve := func(who *person, id string) error {
		_, err := e.personComments("a.test", who).ResolveComment(ctx, connect.NewRequest(&provav1.ResolveCommentRequest{Id: id, Resolved: true}))
		return err
	}
	mine, theirs := comment(vic), comment(rita)
	if !mine.GetCanResolve() || !mine.GetCanDelete() {
		t.Errorf("own comment: %v", mine)
	}
	list, err := e.personComments("a.test", vic).ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: p.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list.Msg.GetComments() {
		if own := c.GetId() == mine.GetId(); c.GetCanResolve() != own || c.GetCanDelete() != own {
			t.Errorf("flags for a viewer: %v", c)
		}
	}
	if err := resolve(vic, theirs.GetId()); code(err) != connect.CodePermissionDenied {
		t.Errorf("viewer resolving: %v", err)
	}
	vc := e.personComments("a.test", vic)
	if _, err := vc.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ParentId: theirs.GetId(), Body: "done", Resolve: true})); code(err) != connect.CodePermissionDenied {
		t.Errorf("viewer resolving with a reply: %v", err)
	}
	if _, err := vc.DeleteComment(ctx, connect.NewRequest(&provav1.DeleteCommentRequest{Id: theirs.GetId()})); code(err) != connect.CodePermissionDenied {
		t.Errorf("viewer deleting: %v", err)
	}
	if err := resolve(vic, mine.GetId()); err != nil {
		t.Error(err)
	}
	if err := resolve(rita, theirs.GetId()); err != nil {
		t.Error(err)
	}
	if _, err := e.personProofs("a.test", rita).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: p.GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED})); err != nil {
		t.Errorf("reviewer approving: %v", err)
	}
	// Rita's own MCP client wrote nothing here, and her role gives her no delete button.
	got, err := e.personProofs("a.test", rita).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
	if err != nil || got.Msg.GetProof().GetCanDelete() {
		t.Errorf("reviewer: %v %v", got.Msg.GetProof().GetCanDelete(), err)
	}
}

// On a restricted app both the team role and the app role count, and neither raises the other.
func TestTeamAndAppRolesBothApply(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := e.join(t, e.orgA, store.RoleOwner)
	apps := e.personApps("a.test", ana)
	name := "Vault " + e.suffix
	created, err := apps.CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: name}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.GetApplication().GetId()
	reviewers := map[string]*person{store.AppViewer: e.join(t, e.orgA, store.TeamReviewer), store.AppEditor: e.join(t, e.orgA, store.TeamReviewer)}
	editor := e.join(t, e.orgA, store.TeamViewer)
	ms := []*provav1.ApplicationMember{{UserId: editor.id.String(), Role: store.AppEditor}}
	for role, p := range reviewers {
		ms = append(ms, &provav1.ApplicationMember{UserId: p.id.String(), Role: role})
	}
	if _, err := apps.SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: id, Restricted: true, Members: ms})); err != nil {
		t.Fatal(err)
	}
	res, err := e.personProofs("a.test", ana).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Vault opens", App: name}))
	if err != nil {
		t.Fatal(err)
	}
	review := func(p *person) error {
		_, err := e.personProofs("a.test", p).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: res.Msg.GetProof().GetId(), Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED}))
		return err
	}
	// A team reviewer who only views the app does not review its proofs.
	if err := review(reviewers[store.AppViewer]); code(err) != connect.CodePermissionDenied {
		t.Errorf("app viewer reviewing: %v", err)
	}
	// Editing the app does not make a team viewer more than a viewer.
	if err := review(editor); code(err) != connect.CodePermissionDenied {
		t.Errorf("team viewer reviewing: %v", err)
	}
	if _, err := e.personApps("a.test", editor).UpdateApplication(ctx, connect.NewRequest(&provav1.UpdateApplicationRequest{Id: id})); code(err) != connect.CodePermissionDenied {
		t.Errorf("team viewer editing the app: %v", err)
	}
	if err := review(reviewers[store.AppEditor]); err != nil {
		t.Errorf("app editor reviewing: %v", err)
	}
}
