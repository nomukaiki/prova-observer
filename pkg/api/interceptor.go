package api

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"

	"github.com/nomukaiki/prova-observer/pkg/auth"
)

// procedureScopes maps RPC method names to the scope they need. Methods that are not
// listed need ScopeAdmin, so a new RPC is closed until it is classified here.
var procedureScopes = map[string]string{
	"GetMe": "",

	"GetProof":         auth.ScopeProofsRead,
	"GetDeletedProof":  auth.ScopeProofsRead,
	"ListProofs":       auth.ScopeProofsRead,
	"GetEvidence":      auth.ScopeProofsRead,
	"GetUpload":        auth.ScopeProofsRead,
	"ListRepositories": auth.ScopeProofsRead,
	"ListApps":         auth.ScopeProofsRead,
	"GetPullRequest":   auth.ScopeProofsRead,
	"ListPullRequests": auth.ScopeProofsRead,
	"GetGitHubApp":     auth.ScopeProofsRead,
	// Agents ask before opening a pull request how to open it (ADR 0038).
	"GetPullRequestWorkflow": auth.ScopeProofsRead,
	"ListApplications":       auth.ScopeProofsRead,
	"GetApplication":         auth.ScopeProofsRead,
	"GetUsage":               auth.ScopeProofsRead,
	// Personal state of the caller; needs only read access to the proofs.
	"SetProofsViewed": auth.ScopeProofsRead,
	"ListComments":    auth.ScopeProofsRead,

	"CreateProof":       auth.ScopeProofsWrite,
	"UpdateProof":       auth.ScopeProofsWrite,
	"SetProofStatus":    auth.ScopeProofsWrite,
	"DeleteProof":       auth.ScopeProofsWrite,
	"RestoreProof":      auth.ScopeProofsWrite,
	"MoveProofs":        auth.ScopeProofsWrite,
	"LinkPullRequest":   auth.ScopeProofsWrite,
	"UnlinkPullRequest": auth.ScopeProofsWrite,
	// People, and agents with the reviewer role (reviews.go, ADR 0043).
	"ReviewProof": auth.ScopeProofsWrite,
	"CloseProof":  auth.ScopeProofsWrite,
	"PostHandoff": auth.ScopeProofsWrite,
	// Review comments (ADR 0023): anyone who can read the proof, agents included.
	"AddComment":     auth.ScopeProofsWrite,
	"ResolveComment": auth.ScopeProofsWrite,
	"EditComment":    auth.ScopeProofsWrite,
	"DeleteComment":  auth.ScopeProofsWrite,

	"AddEvidence":     auth.ScopeEvidenceWrite,
	"CreateUpload":    auth.ScopeEvidenceWrite,
	"SetVideoMarkers": auth.ScopeEvidenceWrite,
	"DeleteEvidence":  auth.ScopeEvidenceWrite,

	// Applications are set up by people (ADR 0017); agents create apps only by naming one
	// on a proof.
	"CreateApplication":         auth.ScopeAdmin,
	"UpdateApplication":         auth.ScopeAdmin,
	"DeleteApplication":         auth.ScopeAdmin,
	"MergeApplication":          auth.ScopeAdmin,
	"SetRepositoryApplication":  auth.ScopeAdmin,
	"SetApplicationAccess":      auth.ScopeAdmin,
	"SetPullRequestWorkflow":    auth.ScopeAdmin,
	"ListPullRequestWorkflows":  auth.ScopeProofsRead,
	"SavePullRequestWorkflow":   auth.ScopeAdmin,
	"DeletePullRequestWorkflow": auth.ScopeAdmin,
	// Agents connect the repository they work in to an app at setup; it never moves a
	// repository from another app (ADR 0020) and needs an editor of the app.
	"ConnectRepository": auth.ScopeProofsWrite,

	// People only (agents and tokens never have admin); changes also need the owner role
	// (members.go).
	"ListMembers":      auth.ScopeAdmin,
	"CreateInvitation": auth.ScopeAdmin,
	"RevokeInvitation": auth.ScopeAdmin,
	"RemoveMember":     auth.ScopeAdmin,
	"SetMemberRole":    auth.ScopeAdmin,
	// Team name and address (ADR 0032): people only, and the owner role (team.go).
	"UpdateTeam":  auth.ScopeAdmin,
	"GetJoinLink": auth.ScopeAdmin,
	"SetJoinLink": auth.ScopeAdmin,
	// Claude auto-connect (ADR 0040): people only; changes need the owner role
	// (trusted_issuers.go).
	"ListTrustedIssuers":  auth.ScopeAdmin,
	"AddTrustedIssuer":    auth.ScopeAdmin,
	"RemoveTrustedIssuer": auth.ScopeAdmin,
	// Sancho monitoring (ADR 0042): people only; changes need the owner role (monitoring.go).
	"GetMonitoring":        auth.ScopeAdmin,
	"SetMonitoring":        auth.ScopeAdmin,
	"DisconnectMonitoring": auth.ScopeAdmin,

	// MCP events (ADR 0051): people read the switch and team admins set it; agents subscribe
	// to what they may read (agent_events.go).
	"GetEventSettings":  auth.ScopeAdmin,
	"SetEventSettings":  auth.ScopeAdmin,
	"PollEvents":        auth.ScopeProofsRead,
	"SubscribeEvents":   auth.ScopeProofsRead,
	"UnsubscribeEvents": auth.ScopeProofsRead,

	// Review lanes (ADR 0044): anyone who reads the app reads its lanes (reviewer agents
	// fetch their brief); people who edit the app change them (lanes.go).
	"ListReviewLanes":  auth.ScopeProofsRead,
	"GetReviewLane":    auth.ScopeProofsRead,
	"SaveReviewLane":   auth.ScopeAdmin,
	"DeleteReviewLane": auth.ScopeAdmin,
	"PreviewExpert":    auth.ScopeAdmin,
	"InstallExpert":    auth.ScopeAdmin,

	// Slack (ADR 0026): people only; slack.go checks who may change what.
	"GetSlackSettings":        auth.ScopeAdmin,
	"ListSlackChannels":       auth.ScopeAdmin,
	"AddSlackSubscription":    auth.ScopeAdmin,
	"UpdateSlackSubscription": auth.ScopeAdmin,
	"RemoveSlackSubscription": auth.ScopeAdmin,
	"DisconnectSlack":         auth.ScopeAdmin,
}

// roleOfMethod maps RPC method names to the role an agent needs for them (ADR 0043):
// builders create and change proofs and evidence, reviewers review. Methods not listed
// need no role (reading, comments). People, CI and API tokens have no roles.
var roleOfMethod = map[string]string{
	"CreateProof":       auth.RoleBuilder,
	"UpdateProof":       auth.RoleBuilder,
	"SetProofStatus":    auth.RoleBuilder,
	"DeleteProof":       auth.RoleBuilder,
	"RestoreProof":      auth.RoleBuilder,
	"MoveProofs":        auth.RoleBuilder,
	"LinkPullRequest":   auth.RoleBuilder,
	"UnlinkPullRequest": auth.RoleBuilder,
	"ConnectRepository": auth.RoleBuilder,
	"AddEvidence":       auth.RoleBuilder,
	"CreateUpload":      auth.RoleBuilder,
	"SetVideoMarkers":   auth.RoleBuilder,
	"DeleteEvidence":    auth.RoleBuilder,

	"ReviewProof": auth.RoleReviewer,
}

var roleWords = map[string]string{
	auth.RoleBuilder:  "build (create proofs and evidence)",
	auth.RoleReviewer: "review proofs",
}

func requiredRole(procedure string) string {
	return roleOfMethod[procedure[strings.LastIndex(procedure, "/")+1:]]
}

func requiredScope(procedure string) string {
	method := procedure[strings.LastIndex(procedure, "/")+1:]
	if s, ok := procedureScopes[method]; ok {
		return s
	}
	return auth.ScopeAdmin
}

// scopeInterceptor rejects calls whose principal lacks the method's scope.
func scopeInterceptor() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			p := auth.From(ctx)
			if p == nil {
				return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
			}
			if scope := requiredScope(req.Spec().Procedure); scope != "" && !p.Can(scope) {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this needs the "+scope+" scope"))
			}
			if role := requiredRole(req.Spec().Procedure); role != "" && !p.HasRole(role) {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New(
					"this MCP client may not "+roleWords[role]+": a person can give it the "+role+" role in Prova under Settings > MCP clients"))
			}
			return next(ctx, req)
		}
	}
}
