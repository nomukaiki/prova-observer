// Command api serves Prova's public origin: the Connect API, uploads, evidence downloads,
// the GitHub webhook, OAuth and sign-in, onboarding files, the web UI, and a proxy to
// the MCP server at /mcp. See .env.example for every variable.
//
// Environment (main ones):
//
//	PROVA_ADDR                listen address (default :8080)
//	PROVA_PUBLIC_URL          origin people and agents use (default http://localhost:8080)
//	PROVA_POSTGRES_URL        database
//	PROVA_TEAM_NAME           name of the team this deployment serves (default "Prova")
//	PROVA_SIGNING_KEY         32+ random bytes (hex or text) signing evidence links
//	PROVA_ADMIN_TOKEN         operator bearer token
//	PROVA_OIDC_*              browser sign-in (Google by default)
//	PROVA_OIDC_ROLES_CLAIM, PROVA_OIDC_ROLES_SOURCE, PROVA_OIDC_ROLE_MAP, PROVA_OIDC_ROLES_MAX_AGE, PROVA_OIDC_SCOPES
//	                          roles from the identity provider (docs/auth.md, ADR 0050)
//	PROVA_MCP_CLIENT_SECRET   shared with the MCP server for token exchange
//	PROVA_MCP_UPSTREAM        MCP server address (default http://localhost:8081)
//	PROVA_STORAGE             local (default) or gcs
//	PROVA_GITHUB_APP_*        GitHub App for PR metadata and comments
//	PROVA_GITHUB_CLIENT_*     the App's OAuth client: Install on GitHub returns to Prova (ADR 0021)
//	PROVA_SLACK_CLIENT_ID, PROVA_SLACK_CLIENT_SECRET  Slack app for notifications (ADR 0026, docs/slack.md)
//	PROVA_SLACK_REDIRECT_URL  its OAuth redirect URL (default PROVA_PUBLIC_URL/slack/oauth)
//	PROVA_SLACK_URL           another Slack, e.g. https://slack-gov.com (default slack.com)
//	PROVA_SANCHO_DEFAULT_ENDPOINT  Sancho collector offered in Settings > Sancho (default
//	                          https://app.sancho.observer, ADR 0042)
//	PROVA_SANCHO_ALLOW_PRIVATE_ENDPOINTS  local development only: let teams' Sancho
//	                          endpoints be http:// or private addresses (default false)
//	PROVA_EVENTS_ALLOW_PRIVATE_CALLBACKS  local development only: let MCP clients receive
//	                          events at http:// or private addresses (default false, ADR 0051)
//	PROVA_GITHUB_API_URL, PROVA_GITHUB_WEB_URL  GitHub Enterprise Server (default github.com)
//
// Without sign-in and without an admin token the deployment is open (local development
// only): every request acts as the operator and OAuth signs in as dev@localhost.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/buildinfo"
	"github.com/nomukaiki/prova-observer/pkg/config"
	"github.com/nomukaiki/prova-observer/pkg/db"
	"github.com/nomukaiki/prova-observer/pkg/events"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/httpserver"
	"github.com/nomukaiki/prova-observer/pkg/live"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/web"
)

func main() {
	log := config.Logger("api")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("api", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger) error {
	pg, err := db.Postgres(ctx)
	if err != nil {
		return err
	}
	defer pg.Close()
	st := store.New(pg)

	publicURL := strings.TrimSuffix(config.String("PROVA_PUBLIC_URL", "http://localhost:8080"), "/")
	org, err := st.EnsureDefaultOrg(ctx, config.String("PROVA_TEAM_NAME", "Prova"))
	if err != nil {
		return fmt.Errorf("default team (did you run migrate?): %w", err)
	}
	orgID := func(*http.Request) (uuid.UUID, error) { return org.ID, nil }

	blobs, err := openBlobStore(ctx)
	if err != nil {
		return err
	}

	adminToken := os.Getenv("PROVA_ADMIN_TOKEN")
	roles, err := auth.ParseRoles(os.Getenv("PROVA_OIDC_ROLES_CLAIM"), os.Getenv("PROVA_OIDC_ROLES_SOURCE"), os.Getenv("PROVA_OIDC_ROLE_MAP"), os.Getenv("PROVA_OIDC_ROLES_MAX_AGE"))
	if err != nil {
		return fmt.Errorf("sign-in: %w", err)
	}
	if roles != nil && os.Getenv("PROVA_OIDC_CLIENT_ID") == "" {
		return errors.New("sign-in: PROVA_OIDC_ROLES_CLAIM needs sign-in: set PROVA_OIDC_CLIENT_ID and PROVA_OIDC_CLIENT_SECRET")
	}
	var sessions *auth.Sessions
	if id := os.Getenv("PROVA_OIDC_CLIENT_ID"); id != "" {
		sessions, err = auth.NewSessions(ctx, auth.SessionsOptions{
			Store: st, PublicURL: publicURL, Issuer: os.Getenv("PROVA_OIDC_ISSUER"), ClientID: id,
			ClientSecret: os.Getenv("PROVA_OIDC_CLIENT_SECRET"), AllowedDomains: list(os.Getenv("PROVA_ALLOWED_DOMAINS")),
			OrgID: orgID, TTL: config.Duration("PROVA_SESSION_TTL", 0), Log: log,
			Scopes: strings.FieldsFunc(os.Getenv("PROVA_OIDC_SCOPES"), func(r rune) bool { return r == ' ' || r == ',' }), Roles: roles,
		})
		if err != nil {
			return fmt.Errorf("sign-in: %w", err)
		}
	}
	open := sessions == nil && adminToken == ""
	var signIn oauth.SignIn = auth.NoSignIn{}
	switch {
	case sessions != nil:
		signIn = sessions
	case open:
		if !isLoopback(publicURL) {
			return errors.New("refusing to start open (no PROVA_OIDC_CLIENT_ID and no PROVA_ADMIN_TOKEN) on a non-localhost PROVA_PUBLIC_URL")
		}
		log.Warn("no sign-in and no PROVA_ADMIN_TOKEN: open local development mode, every request is the operator")
		signIn = &auth.LocalSignIn{Store: st, OrgID: orgID}
	}

	mcpSecret := os.Getenv("PROVA_MCP_CLIENT_SECRET")
	if mcpSecret == "" {
		log.Warn("PROVA_MCP_CLIENT_SECRET not set: the MCP server cannot exchange tokens")
	}
	oa, err := oauth.NewServer(oauth.Options{
		Issuer: publicURL, ResourcePath: "/mcp", ResourceName: "Prova", Scopes: oauth.AgentScopes,
		Store: oauth.NewStore(pg), Data: st, SignIn: signIn, APIResourcePath: "/api",
		ExchangeClientSecret: mcpSecret, Organization: orgID, Logger: log,
	})
	if err != nil {
		return err
	}

	authn := &auth.Authenticator{
		Store: st, OrgID: orgID, AdminToken: adminToken, Sessions: sessions, CI: auth.NewCIVerifier(st), Open: open, Log: log,
		APITokens: func(ctx context.Context, tok string) (uuid.UUID, []string, error) {
			g, err := oa.LookupAPIToken(ctx, tok)
			if err != nil || g == nil {
				return uuid.Nil, nil, err
			}
			return g.AgentID, g.Scopes, nil
		},
	}

	var gh *github.App
	if id := config.Int("PROVA_GITHUB_APP_ID", 0); id != 0 {
		if gh, err = github.NewApp(int64(id), os.Getenv("PROVA_GITHUB_PRIVATE_KEY"), os.Getenv("PROVA_GITHUB_WEBHOOK_SECRET")); err != nil {
			return fmt.Errorf("github app: %w", err)
		}
		gh.ClientID, gh.ClientSecret = os.Getenv("PROVA_GITHUB_CLIENT_ID"), os.Getenv("PROVA_GITHUB_CLIENT_SECRET")
		gh.APIURL = config.String("PROVA_GITHUB_API_URL", gh.APIURL)
		gh.WebURL = os.Getenv("PROVA_GITHUB_WEB_URL")
	}

	hub := live.NewHub(pg, log)
	go hub.Run(ctx)

	key := signingKey(log)
	ev, err := events.NewDispatcher(events.Options{Store: st, SigningKey: key, PublicURL: publicURL,
		AllowPrivateCallbacks: config.Bool("PROVA_EVENTS_ALLOW_PRIVATE_CALLBACKS", false), Logger: log})
	if err != nil {
		return err
	}
	evDone := make(chan struct{})
	evCtx, stopEvents := context.WithCancel(ctx)
	go func() { defer close(evDone); ev.Run(evCtx) }()
	defer func() { stopEvents(); <-evDone }()

	webFS := web.FS()
	if dir := os.Getenv("PROVA_WEB_DIR"); dir != "" {
		webFS = os.DirFS(dir)
	}
	sl := slack.New(os.Getenv("PROVA_SLACK_CLIENT_ID"), os.Getenv("PROVA_SLACK_CLIENT_SECRET"), os.Getenv("PROVA_SLACK_REDIRECT_URL")).WithBaseURL(os.Getenv("PROVA_SLACK_URL"))
	h, err := api.NewHandler(api.Options{
		Store: st, Blob: blobs, PublicURL: publicURL, ResolveOrganization: orgID, SigningKey: key,
		NoEmbeds: !config.Bool("PROVA_EVIDENCE_EMBEDS", true),
		Auth:     authn, OAuth: oa, Sessions: sessions, GitHub: gh, Slack: sl,
		MCPUpstream: config.String("PROVA_MCP_UPSTREAM", "http://localhost:8081"), Web: webFS,
		Limits: api.Limits{
			MaxUploadBytes: int64(config.Int("PROVA_MAX_UPLOAD_MB", 5120)) << 20,
			UploadTTL:      config.Duration("PROVA_UPLOAD_TTL", 0),
		},
		Monitoring: api.MonitoringOptions{
			DefaultEndpoint:       os.Getenv("PROVA_SANCHO_DEFAULT_ENDPOINT"),
			MCPClientSecret:       mcpSecret,
			AllowPrivateEndpoints: config.Bool("PROVA_SANCHO_ALLOW_PRIVATE_ENDPOINTS", false),
		},
		Live:   hub,
		Events: ev,
		Logger: log,
	})
	if err != nil {
		return err
	}
	log.Info("starting", "version", buildinfo.Version, "public_url", publicURL, "team", org.Name, "sign_in", sessions != nil, "provider_roles", sessions.ManagesRoles(), "github_app", gh != nil, "slack", sl != nil)
	return httpserver.Run(ctx, config.String("PROVA_ADDR", ":8080"), h, func(ctx context.Context) error { return pg.Ping(ctx) })
}

func openBlobStore(ctx context.Context) (blob.Store, error) {
	switch config.String("PROVA_STORAGE", "local") {
	case "local":
		return blob.NewLocal(config.String("PROVA_STORAGE_DIR", "./data/blobs"))
	case "gcs":
		return blob.NewGCS(ctx, blob.GCSOptions{Bucket: os.Getenv("PROVA_GCS_BUCKET"), Prefix: os.Getenv("PROVA_GCS_PREFIX"), Endpoint: os.Getenv("PROVA_GCS_ENDPOINT")})
	default:
		return nil, errors.New("PROVA_STORAGE must be local or gcs")
	}
}

func signingKey(log *slog.Logger) []byte {
	k := os.Getenv("PROVA_SIGNING_KEY")
	if b, err := hex.DecodeString(k); err == nil && len(b) >= 32 {
		return b
	}
	if len(k) >= 32 {
		return []byte(k)
	}
	log.Warn("PROVA_SIGNING_KEY not set or shorter than 32 bytes: using a random key, evidence links break on restart")
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isLoopback(publicURL string) bool {
	u, err := url.Parse(publicURL)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
