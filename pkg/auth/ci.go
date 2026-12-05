package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

// GitHubActionsIssuer is the issuer of GitHub Actions OIDC tokens.
const GitHubActionsIssuer = "https://token.actions.githubusercontent.com"

// CIVerifier accepts OIDC tokens from CI systems (GitHub Actions by default) when they
// match a team's trust policy: issuer, audience, repository claim and optional ref pattern.
// No secret is stored in the CI system.
type CIVerifier struct {
	Store *store.Store

	mu        sync.Mutex
	providers map[string]*oidc.Provider
}

// NewCIVerifier returns a verifier backed by the trust_policies table.
func NewCIVerifier(st *store.Store) *CIVerifier {
	return &CIVerifier{Store: st, providers: map[string]*oidc.Provider{}}
}

// LooksLikeJWT reports whether a bearer token is a compact JWS.
func LooksLikeJWT(token string) bool {
	return strings.Count(token, ".") == 2 && strings.HasPrefix(token, "ey")
}

func (v *CIVerifier) provider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if p, ok := v.providers[issuer]; ok {
		return p, nil
	}
	p, err := oidc.NewProvider(context.WithoutCancel(ctx), issuer)
	if err != nil {
		return nil, err
	}
	v.providers[issuer] = p
	return p, nil
}

type ciClaims struct {
	Repository  string `json:"repository"`
	Ref         string `json:"ref"`
	Workflow    string `json:"workflow"`
	RunID       string `json:"run_id"`
	Actor       string `json:"actor"`
	ProjectPath string `json:"project_path"` // GitLab
}

// unverifiedIssuer reads iss without checking the signature, only to pick candidate
// policies; the token is verified against the policy's issuer afterwards.
func unverifiedIssuer(token string) (string, error) {
	parts := strings.Split(token, ".")
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	var c struct {
		Iss string `json:"iss"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return "", err
	}
	return c.Iss, nil
}

// Verify returns a CI principal for token, or nil when no policy accepts it.
func (v *CIVerifier) Verify(ctx context.Context, token string) (*Principal, error) {
	iss, err := unverifiedIssuer(token)
	if err != nil {
		return nil, nil
	}
	policies, err := v.Store.ListTrustPolicies(ctx, uuid.Nil)
	if err != nil {
		return nil, err
	}
	for _, pol := range policies {
		if pol.Issuer != iss {
			continue
		}
		p, err := v.provider(ctx, pol.Issuer)
		if err != nil {
			return nil, fmt.Errorf("ci: discover %s: %w", pol.Issuer, err)
		}
		idt, err := p.Verifier(&oidc.Config{ClientID: pol.Audience}).Verify(ctx, token)
		if err != nil {
			continue
		}
		var c ciClaims
		if err := idt.Claims(&c); err != nil {
			continue
		}
		repo := c.Repository
		if repo == "" {
			repo = c.ProjectPath
		}
		if !slices.ContainsFunc(pol.Repositories, func(r string) bool { return strings.EqualFold(r, repo) }) {
			continue
		}
		if pol.RefPattern != "" {
			if ok, _ := path.Match(pol.RefPattern, c.Ref); !ok {
				continue
			}
		}
		name := "CI: " + repo
		if c.Workflow != "" {
			name += " (" + c.Workflow + ")"
		}
		return &Principal{
			Kind: KindCI, ID: pol.ID.String(), OrgID: pol.OrgID, Name: name,
			Scopes: pol.Scopes, Repositories: []string{repo},
		}, nil
	}
	return nil, nil
}

// ErrNoPolicy is returned by callers that require a CI principal.
var ErrNoPolicy = errors.New("no trust policy accepts this token")
