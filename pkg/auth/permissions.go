package auth

import (
	"slices"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Permission is something a person may do in their team (ADR 0052). Each team role is a
// fixed set of permissions. Agents and API tokens never have more than the person behind
// them; their scopes and roles limit them further.
type Permission string

// Permissions, as GetMe returns them.
const (
	// PermRead reads proofs, evidence, applications and the team's settings.
	PermRead Permission = "read"
	// PermComment writes comments on proofs and resolves threads.
	PermComment Permission = "comment"
	// PermReview gives and clears verdicts, closes proofs and posts hand-offs.
	PermReview Permission = "review"
	// PermPublish creates and changes proofs and evidence.
	PermPublish Permission = "publish"
	// PermApps sets up applications, their review lanes, workflow and Slack messages.
	PermApps Permission = "apps"
	// PermClients manages one's own MCP clients and API tokens.
	PermClients Permission = "clients"
	// PermAllClients manages everyone's MCP clients and API tokens.
	PermAllClients Permission = "all_clients"
	// PermCI manages the trust policies CI workloads sign in with.
	PermCI Permission = "ci"
	// PermTeam manages people, team settings and integrations.
	PermTeam Permission = "team"
)

// AllPermissions are held by team admins and the operator.
var AllPermissions = []Permission{PermRead, PermComment, PermReview, PermPublish, PermApps, PermClients, PermAllClients, PermCI, PermTeam}

var rolePermissions = map[string][]Permission{
	store.TeamViewer:   {PermRead, PermComment, PermClients},
	store.TeamReviewer: {PermRead, PermComment, PermReview, PermClients},
	store.RoleMember:   {PermRead, PermComment, PermReview, PermPublish, PermApps, PermClients},
	store.RoleOwner:    AllPermissions,
}

// RolePermissions returns what a team role may do; nothing for an unknown role.
func RolePermissions(role string) []Permission { return slices.Clone(rolePermissions[role]) }

// Has reports whether the principal may do perm: what the person's team role allows, for
// people and for the agents and API tokens that act for them. Callers without a person (the
// operator, CI workloads, tokens the operator made) are limited only by their scopes.
func (p *Principal) Has(perm Permission) bool {
	if p == nil {
		return false
	}
	if p.Kind == KindOperator || (p.Kind != KindUser && p.UserID == uuid.Nil) {
		return true
	}
	return slices.Contains(rolePermissions[p.Role], perm)
}

// Permissions lists what Has allows.
func (p *Principal) Permissions() []string {
	var out []string
	for _, perm := range AllPermissions {
		if p.Has(perm) {
			out = append(out, string(perm))
		}
	}
	return out
}
