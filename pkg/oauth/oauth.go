// Package oauth is the OAuth 2.1 authorization server for MCP clients, following the MCP
// authorization spec (adapted from the Sancho engine's server):
//
//   - RFC 9728 protected-resource metadata for the MCP endpoint;
//   - RFC 8414 authorization-server metadata, RFC 9207 iss in authorization responses;
//   - authorization code with PKCE (S256 only) for public clients;
//   - RFC 8707 resource indicators: codes and tokens are bound to the MCP endpoint URL;
//   - client registration by Client ID Metadata Documents and RFC 7591 dynamic registration;
//   - refresh-token rotation with reuse detection, RFC 7009 revocation;
//   - RFC 8693 token exchange for the Prova MCP server (a confidential client), which swaps
//     an MCP token or agent token for a short-lived API token instead of forwarding it.
//
// People never act through MCP as themselves. At consent the server creates (or reuses) an
// agent — a bot identity sponsored by the signed-in person — and every code and token is
// issued to that agent.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Grant is the authorization behind a token.
type Grant struct {
	OrgID     uuid.UUID
	AgentID   uuid.UUID
	ClientID  string
	Scopes    []string
	Resource  string
	ExpiresAt time.Time
	// Roles of the agent ("builder", "reviewer"), set by token exchange (ADR 0042).
	Roles []string
}

// HasScope reports whether the grant includes scope.
func (g *Grant) HasScope(scope string) bool { return slices.Contains(g.Scopes, scope) }

// SignIn connects the authorization endpoint to the application's own sign-in.
type SignIn interface {
	// CurrentUser returns the caller signed in to the application in this browser, in the
	// organization they are working in, or nil. The authorization is bound to p.OrgID.
	CurrentUser(r *http.Request) (*auth.Principal, error)
	// StartSignIn answers r so that the browser signs in and then returns to returnTo, a
	// same-origin path with query (the authorization request).
	StartSignIn(w http.ResponseWriter, r *http.Request, returnTo string)
}

// RouteRegistrar is implemented by SignIn hooks that serve their own pages (for example a
// sign-in form) on the authorization server's mux.
type RouteRegistrar interface {
	RegisterRoutes(mux *http.ServeMux)
}

// Scope is an OAuth scope offered to clients.
type Scope struct {
	Name        string
	Description string // shown on the consent page
}

// AgentScopes are the scopes offered to MCP clients. Agents never get admin.
var AgentScopes = []Scope{
	{Name: auth.ScopeProofsRead, Description: "Read proofs, evidence and pull requests of the team"},
	{Name: auth.ScopeProofsWrite, Description: "Create and update proofs and link them to pull requests"},
	{Name: auth.ScopeEvidenceWrite, Description: "Upload screenshots, videos, logs and other evidence"},
}

// Options configures a Server.
type Options struct {
	// Issuer is the public origin of the application, e.g. https://app.example.com. It is
	// the authorization server's issuer identifier.
	Issuer string
	// ResourcePath is the path of the protected resource on the issuer origin, e.g. "/mcp".
	ResourcePath string
	// ResourceName is shown in metadata and on the consent page.
	ResourceName string
	Scopes       []Scope

	Store  *Store
	Data   *store.Store
	SignIn SignIn

	// APIResourcePath is the path of the API on the issuer origin ("/api"). Tokens from
	// token exchange are bound to it.
	APIResourcePath string
	// ExchangeClientID and ExchangeClientSecret authenticate the MCP server at the token
	// endpoint for token exchange. Exchange is off without a secret.
	ExchangeClientID     string
	ExchangeClientSecret string
	// ExchangeTTL is the lifetime of exchanged API tokens (default 15 minutes).
	ExchangeTTL time.Duration

	AccessTTL  time.Duration // default 1h
	RefreshTTL time.Duration // default 30 days
	CodeTTL    time.Duration // default 5 minutes

	// DisableDynamicRegistration turns off RFC 7591 registration (deprecated by MCP
	// 2026-07-28 in favour of client metadata documents).
	DisableDynamicRegistration bool
	// MetadataClient fetches client metadata documents and identity assertion issuers'
	// keys. Nil means a client that only connects to public IP addresses.
	MetadataClient *http.Client

	// Organization returns the team this authorization server signs people in to (from the
	// request's host on a distribution serving many teams). It turns on Claude auto-connect:
	// the JWT bearer grant with identity assertions from the issuers the team trusts
	// (ADR 0040). Nil leaves the grant off.
	Organization func(*http.Request) (uuid.UUID, error)

	Logger *slog.Logger
}

// Server serves the authorization endpoints and protects the resource.
type Server struct {
	o           Options
	issuer      *url.URL
	resource    string
	apiResource string
	log         *slog.Logger
	keys        sync.Map // identity assertion issuer -> *issuerKeys
}

// NewServer validates o and returns a Server.
func NewServer(o Options) (*Server, error) {
	u, err := url.Parse(strings.TrimSuffix(o.Issuer, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return nil, errors.New("oauth: Issuer must be an origin such as https://app.example.com")
	}
	// *.localhost (RFC 6761) lets a distribution serving teams on subdomains run locally.
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) && !strings.HasSuffix(u.Hostname(), ".localhost") {
		return nil, errors.New("oauth: Issuer must use https (http is allowed for localhost only)")
	}
	u.Path = ""
	if !strings.HasPrefix(o.ResourcePath, "/") {
		return nil, errors.New("oauth: ResourcePath must start with /")
	}
	if o.Store == nil || o.SignIn == nil || o.Data == nil {
		return nil, errors.New("oauth: Store, Data and SignIn are required")
	}
	if o.APIResourcePath == "" {
		o.APIResourcePath = "/api"
	}
	if o.ExchangeClientID == "" {
		o.ExchangeClientID = "prova-mcp"
	}
	if o.ExchangeTTL <= 0 {
		o.ExchangeTTL = 15 * time.Minute
	}
	if o.AccessTTL <= 0 {
		o.AccessTTL = time.Hour
	}
	if o.RefreshTTL <= 0 {
		o.RefreshTTL = 30 * 24 * time.Hour
	}
	if o.CodeTTL <= 0 {
		o.CodeTTL = 5 * time.Minute
	}
	if o.ResourceName == "" {
		o.ResourceName = "MCP server"
	}
	if o.MetadataClient == nil {
		o.MetadataClient = publicOnlyClient()
	}
	s := &Server{o: o, issuer: u, resource: u.String() + o.ResourcePath, apiResource: u.String() + o.APIResourcePath, log: o.Logger}
	if s.log == nil {
		s.log = slog.Default()
	}
	return s, nil
}

// Issuer returns the issuer identifier (the public origin).
func (s *Server) Issuer() string { return s.issuer.String() }

// Resource returns the canonical URL of the MCP endpoint (the audience of MCP tokens).
func (s *Server) Resource() string { return s.resource }

// APIResource returns the canonical URL of the API (the audience of exchanged tokens).
func (s *Server) APIResource() string { return s.apiResource }

// ResourceMetadataURL is the RFC 9728 metadata URL for the resource (path-suffixed form).
func (s *Server) ResourceMetadataURL() string {
	return s.Issuer() + "/.well-known/oauth-protected-resource" + s.o.ResourcePath
}

func (s *Server) scopeNames() []string {
	out := make([]string, len(s.o.Scopes))
	for i, sc := range s.o.Scopes {
		out[i] = sc.Name
	}
	return out
}

// RegisterRoutes adds the metadata documents and the /oauth/* endpoints to mux.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	prm := cors(http.HandlerFunc(s.protectedResourceMetadata))
	mux.Handle("/.well-known/oauth-protected-resource", prm)
	mux.Handle("/.well-known/oauth-protected-resource"+s.o.ResourcePath, prm)
	mux.Handle("/.well-known/oauth-authorization-server", cors(http.HandlerFunc(s.authorizationServerMetadata)))
	mux.HandleFunc("/oauth/authorize", s.authorize)
	mux.Handle("/oauth/token", cors(http.HandlerFunc(s.token)))
	mux.Handle("/oauth/revoke", cors(http.HandlerFunc(s.revoke)))
	if !s.o.DisableDynamicRegistration {
		mux.Handle("/oauth/register", cors(http.HandlerFunc(s.register)))
	}
	if rr, ok := s.o.SignIn.(RouteRegistrar); ok {
		rr.RegisterRoutes(mux)
	}
}

// RegistersRoutesOf reports whether RegisterRoutes also registers si's own routes (si is
// the SignIn hook and implements RouteRegistrar), so callers must not register them again.
func (s *Server) RegistersRoutesOf(si any) bool {
	if _, ok := s.o.SignIn.(RouteRegistrar); !ok {
		return false
	}
	return any(s.o.SignIn) == si
}

func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.resource,
		"authorization_servers":    []string{s.Issuer()},
		"scopes_supported":         s.scopeNames(),
		"bearer_methods_supported": []string{"header"},
		"resource_name":            s.o.ResourceName,
	})
}

func (s *Server) authorizationServerMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	md := map[string]any{
		"issuer":                                         s.Issuer(),
		"authorization_endpoint":                         s.Issuer() + "/oauth/authorize",
		"token_endpoint":                                 s.Issuer() + "/oauth/token",
		"revocation_endpoint":                            s.Issuer() + "/oauth/revoke",
		"scopes_supported":                               s.scopeNames(),
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          s.grantTypes(),
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_basic"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"authorization_response_iss_parameter_supported": true,
		"client_id_metadata_document_supported":          true,
	}
	if !s.o.DisableDynamicRegistration {
		md["registration_endpoint"] = s.Issuer() + "/oauth/register"
	}
	writeJSON(w, http.StatusOK, md)
}

func (s *Server) grantTypes() []string {
	g := []string{"authorization_code", "refresh_token", grantTokenExchange}
	if s.o.Organization != nil {
		g = append(g, grantJWTBearer)
	}
	return g
}

// cors allows cross-origin, credential-less calls (browser-based MCP clients).
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
			w.Header().Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// newToken returns prefix + 256+ bits of randomness.
func newToken(prefix string) string { return prefix + rand.Text() + rand.Text() }

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

func isLoopbackHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || h == "[::1]"
}
