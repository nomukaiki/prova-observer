// Package mcpserver is Prova's MCP server. It is a thin client of the Prova API: every
// tool call becomes one or two API calls made as the agent behind the caller's token.
//
// The MCP server never forwards the token an MCP client sent it. It exchanges that token
// (an OAuth access token for the MCP endpoint, or a prova_agt_ agent token) at the
// authorization server for a short-lived API token (RFC 8693), authenticating as the
// confidential client "prova-mcp". People never act through MCP as themselves: every
// token belongs to an agent.
//
// Usage is reported to Sancho (sancho.observer): to the operator's server when SANCHO_TOKEN
// is set, and to a team's own server when its admins connect one in Settings > Sancho
// (ADR 0042). Tool arguments and results are never captured, and agent and team ids are
// hashed.
package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	sancho "github.com/nomukaiki/sancho-observer/sdk/go"
)

// Options configures the MCP server.
type Options struct {
	// APIURL is where the MCP server reaches the API, e.g. http://api:8080 (internal).
	APIURL string
	// PublicURL is the public origin; the MCP endpoint is PublicURL + "/mcp".
	PublicURL string
	// PublicURLFor returns the origin of the team serving r (prova-cloud subdomains).
	PublicURLFor func(r *http.Request) string
	// ClientID and ClientSecret authenticate token exchange (PROVA_MCP_CLIENT_SECRET).
	ClientID     string
	ClientSecret string
	// Sancho reports every team's usage to the operator's Sancho server; nil or a client
	// without SANCHO_TOKEN does nothing.
	Sancho *sancho.Client
	// DisableTeamMonitoring stops reporting teams' usage to the Sancho servers their admins
	// connect in Settings (ADR 0042).
	DisableTeamMonitoring bool
	// TeamMonitoringHTTP sends teams' events. Nil: a client that only reaches public
	// addresses, so a team cannot point the MCP server at private networks.
	TeamMonitoringHTTP *http.Client
	Version            string
	HTTP               *http.Client
	Logger             *slog.Logger
	// FFmpeg is the ffmpeg binary view_evidence uses for video frames; empty looks it up
	// on PATH, "off" disables frames.
	FFmpeg string
}

// Server serves the MCP endpoint.
type Server struct {
	o     Options
	log   *slog.Logger
	mu    sync.Mutex
	cache map[string]exchanged

	monitors teamMonitors

	// streams counts open event streams per agent (events.go); done ends them all.
	streams map[string]int
	done    chan struct{}
	endOnce sync.Once
}

type exchanged struct {
	token   string
	agentID string
	teamID  string
	scopes  []string
	// roles of the agent ("builder", "reviewer"); nil when the API does not say.
	roles []string
	// events: the agent's team lets its MCP clients subscribe to events (ADR 0051).
	events  bool
	expires time.Time
	at      time.Time
}

// rolesTTL is how long an exchanged token is reused before its roles are read again.
const rolesTTL = 2 * time.Minute

// New returns a Server.
func New(o Options) (*Server, error) {
	if o.APIURL == "" || o.PublicURL == "" {
		return nil, errors.New("mcpserver: APIURL and PublicURL are required")
	}
	if o.ClientSecret == "" {
		return nil, errors.New("mcpserver: ClientSecret (PROVA_MCP_CLIENT_SECRET) is required")
	}
	o.APIURL = strings.TrimSuffix(o.APIURL, "/")
	o.PublicURL = strings.TrimSuffix(o.PublicURL, "/")
	if o.ClientID == "" {
		o.ClientID = "prova-mcp"
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	switch o.FFmpeg {
	case "off":
		o.FFmpeg = ""
	case "":
		o.FFmpeg, _ = exec.LookPath("ffmpeg")
	}
	return &Server{o: o, log: o.Logger, cache: map[string]exchanged{}, streams: map[string]int{}, done: make(chan struct{})}, nil
}

// Identify reports the agent and team behind a request to Sancho (hashed by the SDK).
func Identify(_ context.Context, req mcp.Request) sancho.Identity {
	ex := req.GetExtra()
	if ex == nil || ex.TokenInfo == nil {
		return sancho.Identity{}
	}
	team, _ := ex.TokenInfo.Extra["team_id"].(string)
	return sancho.Identity{UserID: ex.TokenInfo.UserID, AccountID: team}
}

func (s *Server) origin(r *http.Request) string {
	if s.o.PublicURLFor != nil {
		if u := s.o.PublicURLFor(r); u != "" {
			return strings.TrimSuffix(u, "/")
		}
	}
	return s.o.PublicURL
}

// Handler returns the streamable HTTP handler for /mcp (stateless).
func (s *Server) Handler() http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		ti := auth.TokenInfoFromContext(r.Context())
		return s.newServer(r.Context(), s.origin(r), ti)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: s.log})
	withEvents := s.eventsHandler(mcpHandler)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := s.origin(r)
		verify := func(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
			return s.verify(ctx, origin, token)
		}
		auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
			ResourceMetadataURL: origin + "/.well-known/oauth-protected-resource/mcp",
		})(withEvents).ServeHTTP(w, r)
	})
}

func cacheKey(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// verify exchanges the client's token for an API token, with a cache so most tool calls
// cost no extra round trip.
func (s *Server) verify(ctx context.Context, origin, token string) (*auth.TokenInfo, error) {
	key := cacheKey(origin + " " + token)
	s.mu.Lock()
	ex, ok := s.cache[key]
	s.mu.Unlock()
	// Re-exchange at least every rolesTTL, so a change of roles reaches tools/list soon; the
	// API checks roles on every call regardless.
	if !ok || time.Until(ex.expires) < time.Minute || time.Since(ex.at) > rolesTTL {
		var err error
		if ex, err = s.exchange(ctx, origin, token); err != nil {
			return nil, err
		}
		s.mu.Lock()
		if len(s.cache) > 10000 {
			for k, v := range s.cache {
				if time.Now().After(v.expires) {
					delete(s.cache, k)
				}
			}
		}
		s.cache[key] = ex
		s.mu.Unlock()
	}
	return &auth.TokenInfo{
		Scopes: ex.scopes, Expiration: ex.expires, UserID: ex.agentID,
		Extra: map[string]any{"api_token": ex.token, "team_id": ex.teamID, "origin": origin, "roles": ex.roles, "events": ex.events},
	}, nil
}

func (s *Server) exchange(ctx context.Context, origin, token string) (exchanged, error) {
	form := url.Values{
		"grant_type":         {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":      {token},
		"subject_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
		"resource":           {origin + "/api"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.o.APIURL+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return exchanged{}, err
	}
	req.Host = hostOf(origin)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", schemeOf(origin))
	req.SetBasicAuth(url.QueryEscape(s.o.ClientID), url.QueryEscape(s.o.ClientSecret))
	resp, err := s.o.HTTP.Do(req)
	if err != nil {
		return exchanged{}, fmt.Errorf("token exchange: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Scope       string `json:"scope"`
		AgentID     string `json:"agent_id"`
		TeamID      string `json:"team_id"`
		// Roles are the agent's roles (ADR 0043); absent from older APIs.
		Roles []string `json:"roles"`
		// Events is absent from older APIs, which have none.
		Events bool   `json:"events"`
		Error  string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	switch {
	case resp.StatusCode == http.StatusOK && body.AccessToken != "":
		return exchanged{
			token: body.AccessToken, agentID: body.AgentID, teamID: body.TeamID, scopes: strings.Fields(body.Scope), roles: body.Roles, events: body.Events, at: time.Now(),
			expires: time.Now().Add(time.Duration(body.ExpiresIn) * time.Second),
		}, nil
	case body.Error == "invalid_grant":
		return exchanged{}, auth.ErrInvalidToken
	default:
		s.log.Error("token exchange failed", "status", resp.StatusCode, "error", body.Error)
		return exchanged{}, fmt.Errorf("token exchange: HTTP %d %s", resp.StatusCode, body.Error)
	}
}

func hostOf(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Host
}

func schemeOf(origin string) string {
	if strings.HasPrefix(origin, "http://") {
		return "http"
	}
	return "https"
}
