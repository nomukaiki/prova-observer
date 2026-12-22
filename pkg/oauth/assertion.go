package oauth

// Claude auto-connect (ADR 0040): the JWT bearer grant (RFC 7523) with an Identity
// Assertion JWT Authorization Grant (ID-JAG) that Claude signs for a member of a Claude
// organization the team trusts, following the MCP enterprise-managed authorization
// extension and https://claude.com/docs/connectors/building/enterprise-managed-auth.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

const (
	grantJWTBearer = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	assertionType  = "oauth-id-jag+jwt"
	// assertionSkew is the clock skew allowed on exp and iat.
	assertionSkew = 60 * time.Second
	// assertionMaxTTL refuses assertions that claim to live longer than this (Claude's live
	// under a minute); it also bounds how long a jti is remembered.
	assertionMaxTTL = 10 * time.Minute
	keysMaxBytes    = 64 << 10
	// keysRefetchGap is how often an unknown kid may make the server fetch the keys again.
	keysRefetchGap = time.Minute
)

var claudeIssuerRE = regexp.MustCompile(`^https://identity\.anthropic\.com/issuers/[A-Za-z0-9_-]{1,100}$`)

// IsClaudeIssuer reports whether s is the issuer URL of a Claude organization, the form
// https://identity.anthropic.com/issuers/<issuer-id> that Claude's auto-connect setup shows.
func IsClaudeIssuer(s string) bool { return claudeIssuerRE.MatchString(s) }

// NormalizeClaudeIssuer trims what people paste around an issuer URL (spaces, a trailing
// slash) and checks it is a Claude issuer.
func NormalizeClaudeIssuer(s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "/")
	if !IsClaudeIssuer(s) {
		return "", errors.New("paste the issuer URL from Claude's auto-connect setup: https://identity.anthropic.com/issuers/…")
	}
	return s, nil
}

// assertionError is a refusal sent to Claude, which shows error_description to the
// administrator when they test the connection.
type assertionError struct{ code, desc string }

func (e *assertionError) Error() string { return e.code + ": " + e.desc }

func refuse(code, format string, args ...any) error {
	return &assertionError{code: code, desc: fmt.Sprintf(format, args...)}
}

// audience is a JWT aud claim: a string or an array of strings.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("must be a string or an array of strings")
	}
	*a = many
	return nil
}

type assertionClaims struct {
	Issuer    string    `json:"iss"`
	Subject   string    `json:"sub"`
	Email     string    `json:"email"`
	Audience  audience  `json:"aud"`
	ClientID  string    `json:"client_id"`
	Resource  audience  `json:"resource"`
	Scope     string    `json:"scope"`
	Tenant    string    `json:"aud_tenant"`
	IssuedAt  *jsonTime `json:"iat"`
	NotBefore *jsonTime `json:"nbf"`
	Expiry    *jsonTime `json:"exp"`
	ID        string    `json:"jti"`
}

type jsonTime struct{ time.Time }

func (t *jsonTime) UnmarshalJSON(b []byte) error {
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return errors.New("must be a number")
	}
	f, err := n.Float64()
	if err != nil {
		return err
	}
	t.Time = time.Unix(int64(f), 0)
	return nil
}

// assertionGrant answers a JWT bearer token request: it validates the assertion, finds
// the team member it names and issues an access token (no refresh token: Claude asks for a
// new assertion when it expires) to that member's agent for the client.
func (s *Server) assertionGrant(w http.ResponseWriter, r *http.Request) {
	ctx, f := r.Context(), r.PostForm
	if s.o.Organization == nil {
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "this server does not accept identity assertions")
		return
	}
	org, err := s.o.Organization(r)
	if err != nil {
		s.log.Error("oauth: assertion team", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	t, err := s.validateAssertion(ctx, org, f.Get("assertion"), f.Get("client_id"), f.Get("resource"), f.Get("scope"))
	var ae *assertionError
	if errors.As(err, &ae) {
		s.log.Info("oauth: identity assertion refused", "error", ae.code, "reason", ae.desc)
		status := http.StatusBadRequest
		if ae.code == "invalid_client" {
			status = http.StatusUnauthorized
		}
		writeOAuthError(w, status, ae.code, ae.desc)
		return
	}
	if err != nil {
		s.log.Error("oauth: identity assertion", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	if !s.agentActive(w, r, t.agentID) {
		return
	}
	out, err := s.o.Store.issue(ctx, *t, "pat_", s.o.AccessTTL, 0)
	if err != nil {
		s.log.Error("oauth: issue tokens", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": out.access,
		"token_type":   "Bearer",
		"expires_in":   int(out.accessTTL.Seconds()),
		"scope":        out.scope,
	})
}

// validateAssertion runs the checks of the enterprise-managed authorization guide in its
// order and returns the token to issue. Refusals are *assertionError.
func (s *Server) validateAssertion(ctx context.Context, org uuid.UUID, raw, clientID, resource, scope string) (*tokenRow, error) {
	// The request's resource parameter (RFC 8707) names the server the token is for.
	if resource != "" && !sameResource(resource, s.resource) {
		return nil, refuse("invalid_target", "unknown resource %q: this server is %s", resource, s.resource)
	}
	if raw == "" {
		return nil, refuse("invalid_request", "the assertion parameter is missing")
	}
	jws, err := jose.ParseSigned(raw, []jose.SignatureAlgorithm{jose.ES256, jose.RS256})
	if err != nil || len(jws.Signatures) != 1 {
		return nil, refuse("invalid_grant", "the assertion is not a JWT signed with ES256 or RS256")
	}
	var c assertionClaims
	if err := json.Unmarshal(jws.UnsafePayloadWithoutVerification(), &c); err != nil {
		return nil, refuse("invalid_grant", "the assertion's claims are malformed: %v", err)
	}

	// 1. Issuer: an exact match for one the team registered, before fetching any keys.
	trusted, err := s.o.Data.IsTrustedIssuer(ctx, org, c.Issuer)
	if err != nil {
		return nil, err
	}
	if !trusted || !IsClaudeIssuer(c.Issuer) {
		return nil, refuse("invalid_grant", "issuer %q is not trusted by this Prova team: a team admin adds it in Settings > MCP clients > Claude auto-connect", c.Issuer)
	}
	// 2 and 3. Keys from the issuer's discovery document, and the signature.
	payload, err := s.verifyWithIssuerKeys(ctx, c.Issuer, jws)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, refuse("invalid_grant", "the assertion's claims are malformed: %v", err)
	}
	// 4. Type.
	if typ, _ := jws.Signatures[0].Protected.ExtraHeaders[jose.HeaderType].(string); !strings.EqualFold(strings.TrimPrefix(strings.ToLower(typ), "application/"), assertionType) {
		return nil, refuse("invalid_grant", "the assertion's typ header must be %s", assertionType)
	}
	// 5. Audience: this authorization server's issuer, alone.
	if len(c.Audience) != 1 || c.Audience[0] != s.Issuer() {
		return nil, refuse("invalid_grant", "the assertion's aud must be %s", s.Issuer())
	}
	// 6. Client.
	if clientID == "" || c.ClientID != clientID {
		return nil, refuse("invalid_grant", "the assertion's client_id does not match the request's")
	}
	// 7. Subject.
	if c.Subject == "" {
		return nil, refuse("invalid_grant", "the assertion has no sub")
	}
	// 8. Time.
	now := time.Now()
	switch {
	case c.Expiry == nil || c.IssuedAt == nil:
		return nil, refuse("invalid_grant", "the assertion needs exp and iat")
	case now.After(c.Expiry.Add(assertionSkew)):
		return nil, refuse("invalid_grant", "the assertion has expired")
	case c.IssuedAt.After(now.Add(assertionSkew)) || (c.NotBefore != nil && c.NotBefore.After(now.Add(assertionSkew))):
		return nil, refuse("invalid_grant", "the assertion is not valid yet")
	case c.Expiry.Sub(c.IssuedAt.Time) > assertionMaxTTL:
		return nil, refuse("invalid_grant", "the assertion lives longer than %s", assertionMaxTTL)
	}
	// 9. Replay.
	if c.ID == "" {
		return nil, refuse("invalid_grant", "the assertion has no jti")
	}
	fresh, err := s.o.Store.consumeAssertionID(ctx, c.Issuer, c.ID, c.Expiry.Add(assertionSkew))
	if err != nil {
		return nil, err
	}
	if !fresh {
		return nil, refuse("invalid_grant", "the assertion was already used")
	}
	// 10. Resource: every value of the claim names this server.
	for _, res := range c.Resource {
		if !sameResource(res, s.resource) {
			return nil, refuse("invalid_grant", "the assertion is for resource %q, not %s", res, s.resource)
		}
	}

	// The client must be one Prova can identify (a Client ID Metadata Document such as
	// Claude's): the agent is named after it.
	if !isMetadataDocumentID(clientID) {
		return nil, refuse("invalid_client", "identity assertions need a client_id that is a client metadata document URL")
	}
	client, reason, err := s.resolveClient(ctx, clientID)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, refuse("invalid_client", "%s", reason)
	}
	scopes, err := s.assertionScopes(scope, c.Scope)
	if err != nil {
		return nil, err
	}

	// Find the member. Claude's sub is opaque: Claude-issued assertions name the member by
	// the e-mail address of their Claude account, and Prova only accepts it for an address
	// it verified itself (an issuer URL is not a secret).
	if c.Email == "" {
		return nil, refuse("invalid_grant", "the assertion has no email")
	}
	user, verified, err := s.o.Data.MemberByEmail(ctx, org, c.Email)
	if errors.Is(err, store.ErrNotFound) {
		return nil, refuse("access_denied", "%s is not a member of this Prova team: a team admin adds them in Settings > People", c.Email)
	}
	if err != nil {
		return nil, err
	}
	if !verified {
		return nil, refuse("access_denied", "Prova has not verified %s: sign in to Prova with it once", c.Email)
	}
	// Claude vouches for the person, but only the identity provider says which roles they have.
	if role, err := s.o.Data.Role(ctx, org, user); err != nil {
		return nil, err
	} else if role == "" {
		return nil, refuse("access_denied", "%s has to sign in to Prova again: its identity provider has not confirmed their roles recently", c.Email)
	}
	agent, err := s.o.Data.EnsureOAuthAgent(ctx, org, user, clientID, client.DisplayName())
	if err != nil {
		return nil, err
	}
	return &tokenRow{family: uuid.New(), clientID: clientID, scope: strings.Join(scopes, " "), resource: s.resource, orgID: org, agentID: agent.ID}, nil
}

// assertionScopes returns the scopes of the token: the request's, else the assertion's,
// else every agent scope.
func (s *Server) assertionScopes(requested, claimed string) ([]string, error) {
	names := strings.Fields(requested)
	if len(names) == 0 {
		names = strings.Fields(claimed)
	}
	offered := s.scopeNames()
	if len(names) == 0 {
		return offered, nil
	}
	var out []string
	for _, n := range names {
		if !slices.Contains(offered, n) {
			return nil, refuse("invalid_scope", "scope %q is not offered", n)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// sameResource compares two resource URLs, ignoring a trailing slash, the host's letter
// case and a default port.
func sameResource(a, b string) bool {
	na, oka := normalizeResource(a)
	nb, okb := normalizeResource(b)
	return oka && okb && na == nb
}

func normalizeResource(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host + strings.TrimSuffix(u.EscapedPath(), "/"), true
}

// issuerKeys is an issuer's key set, fetched through its discovery document.
type issuerKeys struct {
	mu        sync.Mutex
	keys      jose.JSONWebKeySet
	expires   time.Time
	fetchedAt time.Time
}

// verifyWithIssuerKeys verifies the assertion's signature with the issuer's keys, fetching
// them again when they expired or the assertion names a kid they lack. Keys or key URLs in
// the assertion's header are ignored.
func (s *Server) verifyWithIssuerKeys(ctx context.Context, issuer string, jws *jose.JSONWebSignature) ([]byte, error) {
	v, _ := s.keys.LoadOrStore(issuer, &issuerKeys{})
	ik := v.(*issuerKeys)
	ik.mu.Lock()
	defer ik.mu.Unlock()
	kid := jws.Signatures[0].Header.KeyID
	now := time.Now()
	stale := now.After(ik.expires)
	unknown := len(ik.keys.Key(kid)) == 0 && now.Sub(ik.fetchedAt) > keysRefetchGap
	if stale || unknown {
		keys, ttl, err := s.fetchIssuerKeys(ctx, issuer)
		if err != nil {
			if len(ik.keys.Keys) == 0 {
				return nil, refuse("invalid_grant", "Prova could not get the issuer's keys: %v", err)
			}
			s.log.Warn("oauth: issuer keys unavailable, using cached keys", "issuer", issuer, "err", err)
		} else {
			ik.keys, ik.fetchedAt, ik.expires = keys, now, now.Add(ttl)
		}
	}
	candidates := ik.keys.Keys
	if kid != "" {
		candidates = ik.keys.Key(kid)
	}
	for _, k := range candidates {
		if k.IsPublic() && (k.Use == "" || k.Use == "sig") {
			if payload, err := jws.Verify(k); err == nil {
				return payload, nil
			}
		}
	}
	return nil, refuse("invalid_grant", "the assertion's signature does not verify with the issuer's keys")
}

// fetchIssuerKeys reads <issuer>/.well-known/openid-configuration, checks that its issuer
// is the issuer, and fetches the key set at its jwks_uri (https, on the issuer's host).
func (s *Server) fetchIssuerKeys(ctx context.Context, issuer string) (jose.JSONWebKeySet, time.Duration, error) {
	var set jose.JSONWebKeySet
	var disc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if _, err := s.getJSON(ctx, issuer+"/.well-known/openid-configuration", &disc); err != nil {
		return set, 0, fmt.Errorf("discovery document: %w", err)
	}
	if disc.Issuer != issuer {
		return set, 0, errors.New("the discovery document names another issuer")
	}
	iu, _ := url.Parse(issuer)
	ju, err := url.Parse(disc.JWKSURI)
	if err != nil || ju.Scheme != "https" || !strings.EqualFold(ju.Host, iu.Host) {
		return set, 0, errors.New("the discovery document's jwks_uri must be an https URL on the issuer's host")
	}
	h, err := s.getJSON(ctx, disc.JWKSURI, &set)
	if err != nil {
		return set, 0, fmt.Errorf("key set: %w", err)
	}
	ttl := cacheLifetime(h)
	if ttl < time.Minute {
		ttl = time.Minute
	}
	return set, ttl, nil
}

func (s *Server) getJSON(ctx context.Context, u string, v any) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.o.MetadataClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, keysMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > keysMaxBytes {
		return nil, errors.New("too large")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return nil, errors.New("not JSON")
	}
	return res.Header, nil
}
