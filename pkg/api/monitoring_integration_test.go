package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/monitoring"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

const sanchoToken = "sancho_abcdefghijklmnop_abcdefghijklmnopqrstuvwxyz234567abcdefghijklmnopqrst"

// TestMonitoring: team admins connect Sancho (checked with the collector), turn it off and
// on and disconnect; members only read it; the token never comes back to the browser; only
// the MCP server reads the connection, per team (ADR 0042).
func TestMonitoring(t *testing.T) {
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != monitoring.ExportPath || r.Header.Get("Authorization") != "Bearer "+sanchoToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer collector.Close()
	var oa *oauth.Server
	e := setup(t, func(o *api.Options) {
		o.Monitoring = api.MonitoringOptions{DefaultEndpoint: collector.URL, AllowPrivateEndpoints: true}
		var err error
		oa, err = oauth.NewServer(oauth.Options{Issuer: "http://a.localhost", ResourcePath: "/mcp", Store: oauth.NewStore(nil),
			Data: o.Store, SignIn: noSignIn{}, Scopes: oauth.AgentScopes, ExchangeClientID: "prova-mcp", ExchangeClientSecret: "s3cret"})
		if err != nil {
			t.Fatal(err)
		}
		o.OAuth = oa
	})
	ctx := context.Background()
	admin := e.join(t, e.orgA, store.RoleOwner)
	member := e.join(t, e.orgA, store.RoleMember)
	other := e.join(t, e.orgB, store.RoleOwner)
	ac, mc, oc := e.personAccess("a.test", admin), e.personAccess("a.test", member), e.personAccess("b.test", other)

	got, err := ac.GetMonitoring(ctx, connect.NewRequest(&provav1.GetMonitoringRequest{}))
	if err != nil || got.Msg.GetMonitoring() != nil || got.Msg.GetDefaultEndpoint() != collector.URL {
		t.Fatalf("before connecting: %+v %v", got, err)
	}
	if _, err := ac.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: true})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("no token: %v", err)
	}
	if _, err := ac.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: true, Token: "not-a-token"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("malformed token: %v", err)
	}
	wrong := "sancho_bbbbbbbbbbbbbbbb_abcdefghijklmnopqrstuvwxyz234567abcdefghijklmnopqrst"
	if _, err := ac.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: true, Token: wrong})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("token the collector refuses: %v", err)
	}
	if _, err := mc.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: true, Token: sanchoToken})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member connects: %v", err)
	}
	res, err := ac.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: true, Token: sanchoToken}))
	if err != nil {
		t.Fatal(err)
	}
	m := res.Msg.GetMonitoring()
	if !m.GetEnabled() || m.GetEndpoint() != collector.URL || m.GetTokenHint() != "sancho_abcdefghijklmnop" || m.GetUpdatedBy() == "" {
		t.Fatalf("connected: %+v", m)
	}
	if got, err := mc.GetMonitoring(ctx, connect.NewRequest(&provav1.GetMonitoringRequest{})); err != nil || !got.Msg.GetMonitoring().GetEnabled() {
		t.Fatalf("member reads: %+v %v", got, err)
	}
	if got, _ := oc.GetMonitoring(ctx, connect.NewRequest(&provav1.GetMonitoringRequest{})); got.Msg.GetMonitoring() != nil {
		t.Fatalf("other team sees it: %+v", got.Msg)
	}

	readConfig := func(user, secret, team string) (int, monitoring.Config) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.srv.URL+monitoring.ConfigPath+"?team="+team, nil)
		req.Host = "a.test"
		if user != "" {
			req.SetBasicAuth(user, secret)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var cfg monitoring.Config
		_ = json.NewDecoder(resp.Body).Decode(&cfg)
		return resp.StatusCode, cfg
	}
	if status, _ := readConfig("", "", e.orgA.String()); status != http.StatusUnauthorized {
		t.Fatalf("anonymous reads the connection: %d", status)
	}
	if status, _ := readConfig("prova-mcp", "wrong", e.orgA.String()); status != http.StatusUnauthorized {
		t.Fatalf("wrong secret reads the connection: %d", status)
	}
	status, cfg := readConfig("prova-mcp", "s3cret", e.orgA.String())
	if status != http.StatusOK || cfg.Token != sanchoToken || cfg.Endpoint != collector.URL || len(cfg.IdentitySalt) != 64 {
		t.Fatalf("MCP server reads: %d %+v", status, cfg)
	}
	salt := cfg.IdentitySalt
	if status, _ := readConfig("prova-mcp", "s3cret", e.orgB.String()); status != http.StatusNoContent {
		t.Fatalf("team without Sancho: %d", status)
	}

	// Off and on again keep the token (checked again) and the salt.
	if res, err := ac.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: false})); err != nil || res.Msg.GetMonitoring().GetEnabled() {
		t.Fatalf("turn off: %+v %v", res, err)
	}
	if status, _ := readConfig("prova-mcp", "s3cret", e.orgA.String()); status != http.StatusNoContent {
		t.Fatalf("turned off: %d", status)
	}
	if _, err := ac.SetMonitoring(ctx, connect.NewRequest(&provav1.SetMonitoringRequest{Enabled: true})); err != nil {
		t.Fatalf("turn on again: %v", err)
	}
	if _, cfg := readConfig("prova-mcp", "s3cret", e.orgA.String()); cfg.Token != sanchoToken || cfg.IdentitySalt != salt {
		t.Fatalf("after on again: %+v", cfg)
	}
	if _, err := ac.DisconnectMonitoring(ctx, connect.NewRequest(&provav1.DisconnectMonitoringRequest{})); err != nil {
		t.Fatal(err)
	}
	if got, _ := ac.GetMonitoring(ctx, connect.NewRequest(&provav1.GetMonitoringRequest{})); got.Msg.GetMonitoring() != nil {
		t.Fatalf("after disconnect: %+v", got.Msg)
	}
}

type noSignIn struct{}

func (noSignIn) CurrentUser(*http.Request) (*auth.Principal, error) { return nil, nil }
func (noSignIn) StartSignIn(w http.ResponseWriter, _ *http.Request, _ string) {
	w.WriteHeader(http.StatusForbidden)
}

// TestMonitoringConfigWithoutOAuth: a distribution that runs its own OAuth servers (one per
// team) passes the MCP server's credentials in MonitoringOptions instead.
func TestMonitoringConfigWithoutOAuth(t *testing.T) {
	e := setup(t, func(o *api.Options) {
		o.Monitoring = api.MonitoringOptions{MCPClientSecret: "s3cret/+="}
	})
	get := func(user, secret string) int {
		req, _ := http.NewRequest(http.MethodGet, e.srv.URL+monitoring.ConfigPath+"?team="+e.orgA.String(), nil)
		req.Host = "a.test"
		req.SetBasicAuth(user, secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	// The MCP server form-encodes its credentials (RFC 6749 2.3.1).
	if s := get("prova-mcp", "s3cret%2F%2B%3D"); s != http.StatusNoContent {
		t.Fatalf("MCP server: %d", s)
	}
	if s := get("prova-mcp", "s3cret"); s != http.StatusUnauthorized {
		t.Fatalf("wrong secret: %d", s)
	}
	if s := get("someone", "s3cret/+="); s != http.StatusUnauthorized {
		t.Fatalf("wrong client: %d", s)
	}
}
