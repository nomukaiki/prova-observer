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
	"ListProofs":       auth.ScopeProofsRead,
	"GetEvidence":      auth.ScopeProofsRead,
	"GetUpload":        auth.ScopeProofsRead,
	"ListRepositories": auth.ScopeProofsRead,
	"ListApps":         auth.ScopeProofsRead,
	"GetPullRequest":   auth.ScopeProofsRead,
	"ListPullRequests": auth.ScopeProofsRead,
	// Personal state of the caller; needs only read access to the proofs.
	"SetProofsViewed": auth.ScopeProofsRead,

	"CreateProof":       auth.ScopeProofsWrite,
	"UpdateProof":       auth.ScopeProofsWrite,
	"SetProofStatus":    auth.ScopeProofsWrite,
	"DeleteProof":       auth.ScopeProofsWrite,
	"MoveProofs":        auth.ScopeProofsWrite,
	"LinkPullRequest":   auth.ScopeProofsWrite,
	"UnlinkPullRequest": auth.ScopeProofsWrite,

	"AddEvidence":    auth.ScopeEvidenceWrite,
	"CreateUpload":   auth.ScopeEvidenceWrite,
	"DeleteEvidence": auth.ScopeEvidenceWrite,

	// People only (agents and tokens never have admin); changes also need the owner role
	// (members.go).
	"ListMembers":      auth.ScopeAdmin,
	"CreateInvitation": auth.ScopeAdmin,
	"RevokeInvitation": auth.ScopeAdmin,
	"RemoveMember":     auth.ScopeAdmin,
	"SetMemberRole":    auth.ScopeAdmin,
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
			return next(ctx, req)
		}
	}
}
