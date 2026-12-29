package api

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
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
	"ListReviewers":   auth.ScopeProofsRead,
	// Agents read them before they build (ADR 0058).
	"ListRegressionChecks": auth.ScopeProofsRead,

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
	// Agents ask people to review; only people take someone off (people.go, ADR 0056).
	"RequestReview": auth.ScopeProofsWrite,
	"PostHandoff":   auth.ScopeProofsWrite,
	// Builders record results; only people choose the checks (regression.go, ADR 0058).
	"RecordRegressionResults": auth.ScopeProofsWrite,
	"SetRegressionCheck":      auth.ScopeProofsWrite,
	// Review comments (ADR 0023): anyone who can read the proof, agents included.
	"AddComment":     auth.ScopeProofsWrite,
	"ResolveComment": auth.ScopeProofsWrite,
	"EditComment":    auth.ScopeProofsWrite,
	"DeleteComment":  auth.ScopeProofsWrite,

	"AddEvidence":      auth.ScopeEvidenceWrite,
	"CreateUpload":     auth.ScopeEvidenceWrite,
	"SetVideoMarkers":  auth.ScopeEvidenceWrite,
	"SetVideoCaptions": auth.ScopeEvidenceWrite,
	"DeleteEvidence":   auth.ScopeEvidenceWrite,

	// Applications are set up by people (ADR 0017); agents create apps only by naming one
	// on a proof.
	"CreateApplication":         auth.ScopeAdmin,
	"UpdateApplication":         auth.ScopeAdmin,
	"DeleteApplication":         auth.ScopeAdmin,
	"MergeApplication":          auth.ScopeAdmin,
	"SetRepositoryApplication":  auth.ScopeAdmin,
	"SetApplicationAccess":      auth.ScopeAdmin,
	"SetApplicationPeople":      auth.ScopeAdmin,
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

// permissionOf maps RPC method names to the permission a person needs for them, and so the
// agents and API tokens that act for that person (ADR 0052). It comes on top of the scopes
// above; handlers also check ownership and access to the application. A method that is not
// listed is closed to every person until it is classified here (a test fails too).
var permissionOf = map[string]auth.Permission{
	"GetMe": "",

	"GetProof":                 auth.PermRead,
	"GetDeletedProof":          auth.PermRead,
	"ListProofs":               auth.PermRead,
	"SetProofsViewed":          auth.PermRead,
	"GetEvidence":              auth.PermRead,
	"GetUpload":                auth.PermRead,
	"ListRepositories":         auth.PermRead,
	"ListApps":                 auth.PermRead,
	"GetPullRequest":           auth.PermRead,
	"ListPullRequests":         auth.PermRead,
	"GetGitHubApp":             auth.PermRead,
	"GetPullRequestWorkflow":   auth.PermRead,
	"ListPullRequestWorkflows": auth.PermRead,
	"ListApplications":         auth.PermRead,
	"GetApplication":           auth.PermRead,
	"GetUsage":                 auth.PermRead,
	"ListComments":             auth.PermRead,
	"ListReviewLanes":          auth.PermRead,
	"GetReviewLane":            auth.PermRead,
	"ListReviewers":            auth.PermRead,
	"ListRegressionChecks":     auth.PermRead,
	// The team's settings are readable; changing them needs more.
	"ListMembers":        auth.PermRead,
	"ListAgents":         auth.PermRead,
	"ListApiTokens":      auth.PermRead,
	"ListTrustPolicies":  auth.PermRead,
	"ListTrustedIssuers": auth.PermRead,
	"GetMonitoring":      auth.PermRead,
	"GetSlackSettings":   auth.PermRead,
	"GetEventSettings":   auth.PermRead,
	// Events are about proofs the agent may read (agent_events.go).
	"PollEvents":        auth.PermRead,
	"SubscribeEvents":   auth.PermRead,
	"UnsubscribeEvents": auth.PermRead,
	// Anyone may leave the team; removing someone else needs PermTeam (members.go).
	"RemoveMember": auth.PermRead,
	// People may change or stop messages sent to themselves; the rest needs PermApps
	// (slack.go).
	"UpdateSlackSubscription": auth.PermRead,
	"RemoveSlackSubscription": auth.PermRead,

	// Changing other people's comments and threads needs more (comments.go).
	"AddComment":     auth.PermComment,
	"ResolveComment": auth.PermComment,
	"EditComment":    auth.PermComment,
	"DeleteComment":  auth.PermComment,

	"ReviewProof":   auth.PermReview,
	"CloseProof":    auth.PermReview,
	"PostHandoff":   auth.PermReview,
	"RequestReview": auth.PermReview,
	// Choosing what later changes are checked against is part of reviewing.
	"SetRegressionCheck": auth.PermReview,

	"CreateProof":             auth.PermPublish,
	"UpdateProof":             auth.PermPublish,
	"SetProofStatus":          auth.PermPublish,
	"DeleteProof":             auth.PermPublish,
	"RestoreProof":            auth.PermPublish,
	"MoveProofs":              auth.PermPublish,
	"LinkPullRequest":         auth.PermPublish,
	"UnlinkPullRequest":       auth.PermPublish,
	"AddEvidence":             auth.PermPublish,
	"CreateUpload":            auth.PermPublish,
	"SetVideoMarkers":         auth.PermPublish,
	"SetVideoCaptions":        auth.PermPublish,
	"DeleteEvidence":          auth.PermPublish,
	"RecordRegressionResults": auth.PermPublish,
	"ConnectRepository":       auth.PermPublish,

	"CreateApplication":        auth.PermApps,
	"UpdateApplication":        auth.PermApps,
	"DeleteApplication":        auth.PermApps,
	"MergeApplication":         auth.PermApps,
	"SetRepositoryApplication": auth.PermApps,
	"SetApplicationAccess":     auth.PermApps,
	"SetApplicationPeople":     auth.PermApps,
	"SetPullRequestWorkflow":   auth.PermApps,
	"SaveReviewLane":           auth.PermApps,
	"DeleteReviewLane":         auth.PermApps,
	"PreviewExpert":            auth.PermApps,
	"InstallExpert":            auth.PermApps,
	"ListSlackChannels":        auth.PermApps,
	"AddSlackSubscription":     auth.PermApps,

	// Their own; someone else's needs PermAllClients (access.go).
	"GetSetupPrompt":   auth.PermClients,
	"CreateAgent":      auth.PermClients,
	"RotateAgentToken": auth.PermClients,
	"RevokeAgent":      auth.PermClients,
	"SetAgentRoles":    auth.PermClients,
	"CreateApiToken":   auth.PermClients,
	"RevokeApiToken":   auth.PermClients,

	"CreateTrustPolicy": auth.PermCI,
	"DeleteTrustPolicy": auth.PermCI,

	// The team's own workflows are shared by its applications.
	"SavePullRequestWorkflow":   auth.PermTeam,
	"DeletePullRequestWorkflow": auth.PermTeam,
	"CreateInvitation":          auth.PermTeam,
	"RevokeInvitation":          auth.PermTeam,
	"SetMemberRole":             auth.PermTeam,
	"UpdateTeam":                auth.PermTeam,
	"GetJoinLink":               auth.PermTeam,
	"SetJoinLink":               auth.PermTeam,
	"AddTrustedIssuer":          auth.PermTeam,
	"RemoveTrustedIssuer":       auth.PermTeam,
	"SetMonitoring":             auth.PermTeam,
	"DisconnectMonitoring":      auth.PermTeam,
	"SetEventSettings":          auth.PermTeam,
	"DisconnectSlack":           auth.PermTeam,
}

var permissionWords = map[auth.Permission]string{
	auth.PermRead:       "read this team",
	auth.PermComment:    "comment",
	auth.PermReview:     "review proofs",
	auth.PermPublish:    "create or change proofs and evidence",
	auth.PermApps:       "set up applications",
	auth.PermClients:    "connect MCP clients or create API tokens",
	auth.PermAllClients: "manage other people's MCP clients and API tokens",
	auth.PermCI:         "manage CI trust policies",
	auth.PermTeam:       "manage people, team settings and integrations",
}

// needPermission returns permission_denied, in words, unless p may do perm.
func needPermission(p *auth.Principal, perm auth.Permission) error {
	if p.Has(perm) {
		return nil
	}
	what := permissionWords[perm]
	if what == "" {
		what = "do this"
	}
	role := p.Role
	if role == store.RoleOwner {
		role = "admin"
	}
	who := "your role in this team (" + role + ")"
	if p.Kind != auth.KindUser {
		who = "the person this credential acts for (team role " + role + ")"
	}
	return connect.NewError(connect.CodePermissionDenied, errors.New(who+" may not "+what))
}

// roleOfMethod maps RPC method names to the role an agent needs for them (ADR 0043):
// builders create and change proofs and evidence, reviewers review. Methods not listed
// need no role (reading, comments). People, CI and API tokens have no roles.
var roleOfMethod = map[string]string{
	"CreateProof":             auth.RoleBuilder,
	"UpdateProof":             auth.RoleBuilder,
	"SetProofStatus":          auth.RoleBuilder,
	"DeleteProof":             auth.RoleBuilder,
	"RestoreProof":            auth.RoleBuilder,
	"MoveProofs":              auth.RoleBuilder,
	"LinkPullRequest":         auth.RoleBuilder,
	"UnlinkPullRequest":       auth.RoleBuilder,
	"ConnectRepository":       auth.RoleBuilder,
	"AddEvidence":             auth.RoleBuilder,
	"CreateUpload":            auth.RoleBuilder,
	"SetVideoMarkers":         auth.RoleBuilder,
	"SetVideoCaptions":        auth.RoleBuilder,
	"DeleteEvidence":          auth.RoleBuilder,
	"RecordRegressionResults": auth.RoleBuilder,

	"ReviewProof": auth.RoleReviewer,
}

var roleWords = map[string]string{
	auth.RoleBuilder:  "build (create proofs and evidence)",
	auth.RoleReviewer: "review proofs",
}

func requiredRole(procedure string) string {
	return roleOfMethod[procedure[strings.LastIndex(procedure, "/")+1:]]
}

// requiredPermission returns the method's permission and whether it needs one. An unlisted
// method needs one nobody has.
func requiredPermission(procedure string) (auth.Permission, bool) {
	perm, ok := permissionOf[procedure[strings.LastIndex(procedure, "/")+1:]]
	return perm, !ok || perm != ""
}

func requiredScope(procedure string) string {
	method := procedure[strings.LastIndex(procedure, "/")+1:]
	if s, ok := procedureScopes[method]; ok {
		return s
	}
	return auth.ScopeAdmin
}

// scopeInterceptor rejects calls whose principal lacks the method's scope, permission or role.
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
			if perm, needed := requiredPermission(req.Spec().Procedure); needed {
				if err := needPermission(p, perm); err != nil {
					return nil, err
				}
			}
			if role := requiredRole(req.Spec().Procedure); role != "" && !p.HasRole(role) {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New(
					"this MCP client may not "+roleWords[role]+": a person can give it the "+role+" role in Prova under Settings > MCP clients"))
			}
			return next(ctx, req)
		}
	}
}
