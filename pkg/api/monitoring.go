package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/monitoring"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Sancho monitoring per team (ADR 0042): team admins connect the team to a Sancho server
// in Settings > Sancho; the MCP server reads the connection at monitoring.ConfigPath and
// reports the team's MCP usage there.

// MonitoringOptions configures Sancho monitoring per team.
type MonitoringOptions struct {
	// DefaultEndpoint is the collector offered in Settings (default monitoring.DefaultEndpoint).
	DefaultEndpoint string
	// AllowPrivateEndpoints lets teams use http:// and private addresses (local development
	// and tests only: on a shared deployment it would let a team reach internal services).
	AllowPrivateEndpoints bool
	// MCPClientID and MCPClientSecret are the MCP server's token exchange credentials
	// (PROVA_MCP_CLIENT_SECRET), which it presents to read a team's connection. Empty: the
	// OAuth server's exchange client is checked instead (Options.OAuth).
	MCPClientID     string
	MCPClientSecret string
	// HTTP checks tokens with the collector. Nil: a client that only reaches public addresses
	// (any address with AllowPrivateEndpoints).
	HTTP *http.Client
}

func (s *Server) monitoringHTTP() *http.Client {
	switch {
	case s.o.Monitoring.HTTP != nil:
		return s.o.Monitoring.HTTP
	case s.o.Monitoring.AllowPrivateEndpoints:
		return &http.Client{Timeout: monitoringTimeout}
	}
	return monitoring.PublicOnlyClient(monitoringTimeout)
}

const monitoringTimeout = 10 * time.Second

func (s *Server) defaultSanchoEndpoint() string {
	if s.o.Monitoring.DefaultEndpoint != "" {
		return s.o.Monitoring.DefaultEndpoint
	}
	return monitoring.DefaultEndpoint
}

func (s *Server) sealer() *monitoring.Sealer { return monitoring.NewSealer(s.o.SigningKey) }

func toMonitoring(m store.TeamMonitoring) *provav1.Monitoring {
	return &provav1.Monitoring{Enabled: m.Enabled, Endpoint: m.Endpoint, TokenHint: m.TokenHint,
		UpdatedBy: m.UpdatedBy, UpdateTime: ts(m.UpdatedAt)}
}

func needMonitoringAdmin(p *auth.Principal) error {
	if !isTeamAdmin(p) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can change Sancho monitoring"))
	}
	return nil
}

// GetMonitoring implements AccessService.
func (s *Server) GetMonitoring(ctx context.Context, _ *connect.Request[provav1.GetMonitoringRequest]) (*connect.Response[provav1.GetMonitoringResponse], error) {
	p := principal(ctx)
	if p.Kind != auth.KindUser && p.Kind != auth.KindOperator {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("people only"))
	}
	out := &provav1.GetMonitoringResponse{DefaultEndpoint: s.defaultSanchoEndpoint()}
	switch m, err := s.st.GetTeamMonitoring(ctx, p.OrgID); {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return nil, storeErr(err, "monitoring")
	default:
		out.Monitoring = toMonitoring(m)
	}
	return connect.NewResponse(out), nil
}

// SetMonitoring implements AccessService.
func (s *Server) SetMonitoring(ctx context.Context, req *connect.Request[provav1.SetMonitoringRequest]) (*connect.Response[provav1.SetMonitoringResponse], error) {
	p := principal(ctx)
	if err := needMonitoringAdmin(p); err != nil {
		return nil, err
	}
	cur, err := s.st.GetTeamMonitoring(ctx, p.OrgID)
	exists := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, storeErr(err, "monitoring")
	}
	next := cur
	next.Enabled = req.Msg.GetEnabled()
	if e := req.Msg.GetEndpoint(); e != "" || !exists {
		if e == "" {
			e = s.defaultSanchoEndpoint()
		}
		if next.Endpoint, err = monitoring.NormalizeEndpoint(e, s.o.Monitoring.AllowPrivateEndpoints); err != nil {
			return nil, invalid("%s", err.Error())
		}
	}
	token := req.Msg.GetToken()
	switch {
	case token != "":
		if next.TokenHint, err = monitoring.ParseToken(token); err != nil {
			return nil, invalid("%s", err.Error())
		}
	case !exists:
		return nil, invalid("paste a Sancho ingest token to connect")
	default:
		if token, err = s.sealer().Open(cur.TokenSealed); err != nil {
			return nil, invalid("%s", err.Error())
		}
	}
	// Check with the collector whenever monitoring ends up on, so a wrong token or address
	// shows here instead of silently sending nothing.
	if next.Enabled {
		if err := monitoring.Check(ctx, s.monitoringHTTP(), next.Endpoint, token); err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
	}
	if next.TokenSealed, err = s.sealer().Seal(token); err != nil {
		return nil, storeErr(err, "monitoring")
	}
	if !exists {
		next.IdentitySalt = monitoring.NewSalt()
	}
	if err := s.st.SaveTeamMonitoring(ctx, p.OrgID, p.UserID, next); err != nil {
		return nil, storeErr(err, "monitoring")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "monitoring.set", next.Endpoint,
		map[string]any{"enabled": next.Enabled, "token": next.TokenHint})
	saved, err := s.st.GetTeamMonitoring(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "monitoring")
	}
	return connect.NewResponse(&provav1.SetMonitoringResponse{Monitoring: toMonitoring(saved)}), nil
}

// DisconnectMonitoring implements AccessService.
func (s *Server) DisconnectMonitoring(ctx context.Context, _ *connect.Request[provav1.DisconnectMonitoringRequest]) (*connect.Response[provav1.DisconnectMonitoringResponse], error) {
	p := principal(ctx)
	if err := needMonitoringAdmin(p); err != nil {
		return nil, err
	}
	if err := s.st.DeleteTeamMonitoring(ctx, p.OrgID); err != nil {
		return nil, storeErr(err, "monitoring")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "monitoring.disconnect", "", nil)
	return connect.NewResponse(&provav1.DisconnectMonitoringResponse{}), nil
}

// isMCPClient reports whether r authenticates as the MCP server (HTTP Basic with its token
// exchange credentials, form-encoded as RFC 6749 section 2.3.1 asks).
func (s *Server) isMCPClient(r *http.Request) bool {
	m := s.o.Monitoring
	if m.MCPClientSecret == "" {
		return s.o.OAuth != nil && s.o.OAuth.IsExchangeClient(r)
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		return false
	}
	if v, err := url.QueryUnescape(id); err == nil {
		id = v
	}
	if v, err := url.QueryUnescape(secret); err == nil {
		secret = v
	}
	want := m.MCPClientID
	if want == "" {
		want = "prova-mcp"
	}
	return id == want && subtle.ConstantTimeCompare([]byte(secret), []byte(m.MCPClientSecret)) == 1
}

// monitoringConfig serves a team's Sancho connection to the MCP server (and only to it:
// it authenticates as the token exchange client). 204 means the team does not monitor.
func (s *Server) monitoringConfig(w http.ResponseWriter, r *http.Request) {
	if !s.isMCPClient(r) {
		http.Error(w, "only the Prova MCP server can read this", http.StatusUnauthorized)
		return
	}
	team, err := uuid.Parse(r.URL.Query().Get("team"))
	if err != nil {
		http.Error(w, "team is required", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	m, err := s.st.GetTeamMonitoring(r.Context(), team)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !m.Enabled) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		s.log.Error("monitoring config", "err", err)
		http.Error(w, "try again later", http.StatusServiceUnavailable)
		return
	}
	token, err := s.sealer().Open(m.TokenSealed)
	if err != nil {
		s.log.Warn("monitoring config: cannot open the team's Sancho token", "team", team, "err", err)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(monitoring.Config{Endpoint: m.Endpoint, Token: token, IdentitySalt: m.IdentitySalt})
}
