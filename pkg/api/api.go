// Package api serves everything on Prova's public origin except the MCP endpoint itself:
// the Connect API (gRPC, gRPC-Web and JSON over HTTP) under /api, tus uploads under
// /uploads, signed evidence downloads under /blobs, the GitHub App webhook, the OAuth
// authorization server, Add to Slack, browser sign-in, onboarding material under /setup, a reverse
// proxy to the MCP server at /mcp, and the web UI.
//
// Distributions (prova-cloud) build their own handler from Options: ResolveOrganization
// maps requests to teams, PublicURLFor gives each team its origin, and Register adds
// routes such as sign-up.
package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/events"
	"github.com/nomukaiki/prova-observer/pkg/experts"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/live"
	"github.com/nomukaiki/prova-observer/pkg/monitoring"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/setup"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Limits bounds request sizes.
type Limits struct {
	// MaxInlineBytes caps AddEvidence content (default 8 MiB).
	MaxInlineBytes int64
	// MaxUploadBytes caps one resumable upload (default 5 GiB).
	MaxUploadBytes int64
	// MaxPartBytes caps one tus PATCH request (default 64 MiB).
	MaxPartBytes int64
	// UploadTTL is how long an upload may stay unfinished (default 24h).
	UploadTTL time.Duration
}

// Options configures the handler.
type Options struct {
	Store *store.Store
	Blob  blob.Store
	// PublicURL is the origin people and agents use, e.g. https://prova.example.com.
	PublicURL string
	// PublicURLFor returns the origin of the team serving r (prova-cloud: the team's
	// subdomain). Nil means PublicURL.
	PublicURLFor func(r *http.Request) string
	// ResolveOrganization returns the team a request acts in. The engine serves one team.
	ResolveOrganization func(r *http.Request) (uuid.UUID, error)
	// SigningKey signs evidence download URLs (at least 32 bytes).
	SigningKey []byte
	// NoEmbeds turns off embed URLs: long-lived links to synthetic screenshots and videos
	// that agents put in pull request descriptions (ADR 0016).
	NoEmbeds bool

	Auth     *auth.Authenticator
	OAuth    *oauth.Server  // optional
	Sessions *auth.Sessions // optional
	GitHub   *github.App    // optional
	// Slack is the Slack app for notifications (ADR 0026); nil turns Slack off.
	Slack *slack.App
	// InstallationOrg chooses the team for a new GitHub App installation that arrives by
	// webhook. Nil means the team ResolveOrganization returns for the webhook request
	// (single-team engine). store.ErrNotFound leaves the installation unlinked until someone
	// connects it with the install button (/github/setup, ADR 0021).
	InstallationOrg func(ctx context.Context, r *http.Request, installationID int64, account string) (uuid.UUID, error)

	// MCPUpstream is the URL of the MCP server process; /mcp is proxied to it.
	MCPUpstream string
	// Web is the built web UI (index.html at the root). Nil serves a placeholder.
	Web fs.FS
	// Lupa turns on usage analytics in the web UI (ADR 0059). Nil, the engine's own default,
	// means none: the page has no analytics script and nothing about its use leaves it.
	Lupa *Lupa

	Limits Limits
	// Monitoring configures Sancho monitoring per team (ADR 0042).
	Monitoring MonitoringOptions
	// Interceptors run after authentication and scope checks, e.g. plan limits.
	Interceptors []connect.Interceptor
	// Middleware wraps the whole handler (outermost first).
	Middleware []func(http.Handler) http.Handler
	// Register adds routes to the mux before the web UI fallback.
	Register func(mux *http.ServeMux)
	// AccountURL is the account service of a distribution hosting many teams; the web UI
	// links to it to switch teams and invite people. Empty hides those links.
	AccountURL string
	// AccountMenu fills the menu under the person's name at the top right: the teams they
	// are in and links such as Create a team (ADR 0033). Nil, or a nil result, leaves the
	// menu with the person, their role in this team and Sign out.
	AccountMenu func(ctx context.Context, team uuid.UUID, user uuid.UUID) (*AccountMenu, error)
	// StorageQuota returns a team's storage limit, shown on the Usage page (ADR 0019).
	// Nil, or a zero LimitBytes, means no limit. Enforcing it is up to the distribution
	// (Interceptors, Middleware), which can read the team's total with
	// store.TeamStorageBytes.
	StorageQuota func(ctx context.Context, org uuid.UUID) (StorageQuota, error)
	// TeamAddress lets team admins change the address of their team on a distribution
	// that gives each team its own (ADR 0032). Nil: teams have no address of their own
	// and only the name can change.
	TeamAddress *TeamAddress
	// TeamSettingsURL is where team admins rename, move or delete a team on a distribution
	// that manages teams outside the team (ADR 0036). Set: Settings > Team shows the team
	// read-only with a link there, and UpdateTeam is refused. Nil: Settings > Team edits it.
	TeamSettingsURL func(org store.Org) string
	// TeamIconURL returns where the team's square logo is served, or "" when it has none
	// (ADR 0036). The web UI shows it beside the team's name.
	TeamIconURL func(ctx context.Context, org store.Org) string
	// Invitations replaces the engine's own invitations on a distribution that signs people
	// in itself (AccountURL set), so team admins still add people from Settings (ADR 0034).
	// Nil there: Settings links to AccountURL to invite people instead.
	Invitations *Invitations
	// Live fans database changes out to open pages through GET /api/events (ADR 0025).
	// The caller runs it (Hub.Run). Nil turns live updates off: pages show what they
	// loaded until reloaded.
	Live *live.Hub
	// Events delivers events to agents that subscribe through MCP (ADR 0051). The caller runs
	// it (Dispatcher.Run). Nil: teams cannot turn events on.
	Events *events.Dispatcher
	// FetchExpert reads a review expert package for InstallExpert and PreviewExpert
	// (ADR 0044). Nil fetches it from codeload.github.com.
	FetchExpert func(ctx context.Context, l experts.Location) (experts.Fetched, error)

	Logger *slog.Logger
}

// Server implements the Connect services.
type Server struct {
	o   Options
	st  *store.Store
	log *slog.Logger
}

type originKey struct{}

// NewHandler returns the HTTP handler for the public origin.
func NewHandler(o Options) (http.Handler, error) {
	if o.Store == nil || o.Blob == nil || o.Auth == nil || o.ResolveOrganization == nil {
		return nil, errors.New("api: Store, Blob, Auth and ResolveOrganization are required")
	}
	if len(o.SigningKey) < 32 {
		return nil, errors.New("api: SigningKey must be at least 32 bytes")
	}
	if _, err := url.Parse(o.PublicURL); err != nil || o.PublicURL == "" {
		return nil, errors.New("api: PublicURL is required")
	}
	if o.Lupa != nil {
		if err := o.Lupa.validate(); err != nil {
			return nil, err
		}
	}
	o.PublicURL = strings.TrimSuffix(o.PublicURL, "/")
	if o.Limits.MaxInlineBytes <= 0 {
		o.Limits.MaxInlineBytes = 8 << 20
	}
	if o.Limits.MaxUploadBytes <= 0 {
		o.Limits.MaxUploadBytes = 5 << 30
	}
	if o.Limits.MaxPartBytes <= 0 {
		o.Limits.MaxPartBytes = 64 << 20
	}
	if o.Limits.UploadTTL <= 0 {
		o.Limits.UploadTTL = 24 * time.Hour
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	s := &Server{o: o, st: o.Store, log: o.Logger}

	interceptors := append([]connect.Interceptor{scopeInterceptor()}, o.Interceptors...)
	opts := []connect.HandlerOption{
		connect.WithInterceptors(interceptors...),
		connect.WithReadMaxBytes(int(o.Limits.MaxInlineBytes) + 1<<20),
	}
	api := http.NewServeMux()
	api.Handle(provav1connect.NewProofServiceHandler(s, opts...))
	api.Handle(provav1connect.NewEvidenceServiceHandler(s, opts...))
	api.Handle(provav1connect.NewRepositoryServiceHandler(s, opts...))
	api.Handle(provav1connect.NewAccessServiceHandler(s, opts...))
	api.Handle(provav1connect.NewApplicationServiceHandler(s, opts...))
	api.Handle(provav1connect.NewUsageServiceHandler(s, opts...))
	api.Handle(provav1connect.NewCommentServiceHandler(s, opts...))
	api.Handle(provav1connect.NewSlackServiceHandler(s, opts...))
	api.Handle(provav1connect.NewReviewLaneServiceHandler(s, opts...))
	api.Handle(provav1connect.NewEventServiceHandler(s, opts...))
	api.HandleFunc("GET /events", s.events)

	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", noStore(o.Auth.Middleware(api))))
	mux.HandleFunc("/uploads/{id}", s.tus)
	mux.HandleFunc("GET /blobs/{id}", s.serveBlob)
	mux.HandleFunc("HEAD /blobs/{id}", s.serveBlob)
	mux.HandleFunc("GET /embed/{id}/{file}", s.serveEmbed)
	mux.HandleFunc("HEAD /embed/{id}/{file}", s.serveEmbed)
	if o.GitHub != nil {
		mux.HandleFunc("POST /github/webhook", s.webhook)
		if o.GitHub.LinksInstalls() {
			mux.HandleFunc("GET /github/install", s.githubInstall)
			mux.HandleFunc("GET /github/setup", s.githubSetup)
		}
	}
	if o.Slack != nil {
		mux.HandleFunc("GET /slack/install", s.slackInstall)
		mux.HandleFunc("GET /slack/oauth", s.slackOAuth)
	}
	mux.HandleFunc("GET /setup/skill.md", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(setup.Skill()))
	})
	mux.HandleFunc("GET /setup/pr-workflow.md", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(setup.PRWorkflowGuide()))
	})
	mux.HandleFunc("GET /setup/prompt.md", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		origin := s.publicURL(r.Context())
		_, _ = w.Write([]byte(setup.Prompt(origin, origin+"/mcp", "")))
	})
	mux.HandleFunc("GET "+monitoring.ConfigPath, s.monitoringConfig)
	if o.OAuth != nil {
		o.OAuth.RegisterRoutes(mux)
	}
	// The OAuth server registers its SignIn hook's routes; with OIDC that hook is Sessions.
	if o.Sessions != nil && (o.OAuth == nil || !o.OAuth.RegistersRoutesOf(o.Sessions)) {
		o.Sessions.RegisterRoutes(mux)
	}
	if o.MCPUpstream != "" {
		up, err := url.Parse(o.MCPUpstream)
		if err != nil {
			return nil, err
		}
		mux.Handle("/mcp", mcpProxy(up))
	}
	if o.Register != nil {
		o.Register(mux)
	}
	mux.Handle("/", spa(o.Web, s.publicURL, o.Lupa))

	var h http.Handler = mux
	h = s.withOrigin(h)
	for i := len(o.Middleware) - 1; i >= 0; i-- {
		h = o.Middleware[i](h)
	}
	return securityHeaders(h), nil
}

func (s *Server) withOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := s.o.PublicURL
		if s.o.PublicURLFor != nil {
			if u := s.o.PublicURLFor(r); u != "" {
				origin = strings.TrimSuffix(u, "/")
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), originKey{}, origin)))
	})
}

func (s *Server) publicURL(ctx context.Context) string {
	if v, ok := ctx.Value(originKey{}).(string); ok {
		return v
	}
	return s.o.PublicURL
}

// mcpProxy forwards /mcp to the MCP server, keeping the client's Host so the MCP server
// can build resource URLs for the right team, and streaming responses (SSE).
func mcpProxy(up *url.URL) http.Handler {
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(up)
			pr.Out.URL.Path = "/mcp"
			pr.Out.URL.RawPath = ""
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
		},
		FlushInterval: -1,
	}
	return p
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
