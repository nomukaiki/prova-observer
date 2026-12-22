// Package auth identifies callers. Every request resolves to one Principal acting in one
// team (organization): a person signed in with OIDC, an agent (MCP client), a CI workload
// (OIDC trust policy), an API token, or the operator (PROVA_ADMIN_TOKEN).
package auth

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Kind of principal.
type Kind string

const (
	KindUser     Kind = "user"
	KindAgent    Kind = "agent"
	KindCI       Kind = "ci"
	KindToken    Kind = "token"
	KindOperator Kind = "operator"
)

// Scopes.
const (
	ScopeProofsRead    = "proofs:read"
	ScopeProofsWrite   = "proofs:write"
	ScopeEvidenceWrite = "evidence:write"
	// ScopeAdmin manages agents, API tokens and trust policies. Only people and the
	// operator have it.
	ScopeAdmin = "admin"
)

// AgentScopes are granted to agents, CI workloads and API tokens by default.
var AgentScopes = []string{ScopeProofsRead, ScopeProofsWrite, ScopeEvidenceWrite}

// AllScopes are held by people and the operator.
var AllScopes = []string{ScopeProofsRead, ScopeProofsWrite, ScopeEvidenceWrite, ScopeAdmin}

// Principal is the caller of a request.
type Principal struct {
	Kind  Kind
	ID    string // user, agent, token or policy id; "operator"
	OrgID uuid.UUID
	// UserID is the person (for agents: the sponsor; for API tokens: who created it);
	// uuid.Nil when there is none.
	UserID  uuid.UUID
	AgentID uuid.UUID
	Name    string
	Email   string
	// Role is the team role of the person UserID (ADR 0052), also for agents and API tokens,
	// which never do more than their person (Has).
	Role   string
	Scopes []string
	// Repositories limits writes to these "owner/name" repositories; nil means all.
	Repositories []string
	// SessionCSRF is the CSRF token of a browser session (empty for bearer tokens).
	SessionCSRF string
	// Roles of an agent: "builder" and/or "reviewer" (ADR 0043); nil for other kinds.
	Roles []string
}

// Agent roles (ADR 0043), as stored in agents.roles.
const (
	RoleBuilder  = "builder"
	RoleReviewer = "reviewer"
)

// HasRole reports whether the principal may act in role. Only agents have roles; people,
// CI workloads, API tokens and the operator are not limited by them.
func (p *Principal) HasRole(role string) bool {
	if p == nil {
		return false
	}
	if p.Kind != KindAgent {
		return true
	}
	return slices.Contains(p.Roles, role)
}

// Can reports whether the principal holds scope.
func (p *Principal) Can(scope string) bool { return p != nil && slices.Contains(p.Scopes, scope) }

// AllowsRepository reports whether the principal may link proofs to repo ("owner/name").
func (p *Principal) AllowsRepository(repo string) bool {
	if p.Repositories == nil {
		return true
	}
	return slices.ContainsFunc(p.Repositories, func(r string) bool { return strings.EqualFold(r, repo) })
}

// AuthorKind is the value stored as proofs.author_kind.
func (p *Principal) AuthorKind() string {
	switch p.Kind {
	case KindAgent:
		return "agent"
	case KindCI:
		return "ci"
	case KindToken:
		return "token"
	default:
		return "user"
	}
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// From returns the principal in ctx, or nil.
func From(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}
