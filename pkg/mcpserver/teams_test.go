package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	sancho "github.com/nomukaiki/sancho-observer/sdk/go"
)

// TestTeamMonitoring checks that a team that connected Sancho gets its requests reported to
// its own collector with its own token, hashed ids and no payloads, and that another team's
// requests are not.
func TestTeamMonitoring(t *testing.T) {
	var (
		mu     sync.Mutex
		bodies []string
		auths  []string
	)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer collector.Close()

	var enabled atomic.Bool
	enabled.Store(true)
	var configCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/mcp/monitoring" {
			w.WriteHeader(404)
			return
		}
		configCalls.Add(1)
		if id, secret, _ := r.BasicAuth(); id != "prova-mcp" || secret != "s3cret" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("team") != "team-a" || !enabled.Load() {
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"endpoint": collector.URL, "token": "sancho_team_a_token", "identity_salt": "salt-a"})
	}))
	defer api.Close()

	s, err := New(Options{APIURL: api.URL, PublicURL: "http://localhost:8080", ClientSecret: "s3cret", TeamMonitoringHTTP: collector.Client()})
	if err != nil {
		t.Fatal(err)
	}
	call := func(team string) {
		t.Helper()
		ti := &auth.TokenInfo{UserID: "agent-1", Extra: map[string]any{"team_id": team}}
		srv := s.newServer(context.Background(), "http://localhost:8080", ti)
		ct, st := mcp.NewInMemoryTransports()
		ctx := context.Background()
		if _, err := srv.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cs.ListTools(ctx, nil); err != nil {
			t.Fatal(err)
		}
		_ = cs.Close()
	}
	call("team-a")
	call("team-a") // the connection is cached
	call("team-b")
	if n := configCalls.Load(); n != 2 {
		t.Errorf("read the connection %d times, want 2 (once per team)", n)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.ShutdownTeamMonitoring(ctx)

	mu.Lock()
	defer mu.Unlock()
	all := strings.Join(bodies, "\n")
	if len(bodies) == 0 || !strings.Contains(all, `"tools/list"`) {
		t.Fatalf("collector got %q, want tools/list events", all)
	}
	for _, a := range auths {
		if a != "Bearer sancho_team_a_token" {
			t.Errorf("Authorization = %q, want the team's token", a)
		}
	}
	if strings.Contains(all, "agent-1") || strings.Contains(all, "team-a") {
		t.Error("ids were sent unhashed")
	}
	if strings.Contains(all, `"arguments"`) || strings.Contains(all, `"result"`) {
		t.Error("payloads were sent")
	}
	if strings.Count(all, `"tools/list"`) != 2 {
		t.Errorf("got %d tools/list events, want 2 (team-b is not monitored)", strings.Count(all, `"tools/list"`))
	}
}

// TestTeamMonitoringOff checks that a team that turned monitoring off gets no client after
// the cached connection expires.
func TestTeamMonitoringOff(t *testing.T) {
	var on atomic.Bool
	on.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !on.Load() {
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"endpoint": "http://127.0.0.1:1", "token": "sancho_x", "identity_salt": "s"})
	}))
	defer api.Close()
	s, _ := New(Options{APIURL: api.URL, PublicURL: "http://localhost:8080", ClientSecret: "s3cret"})
	ctx := context.Background()
	if s.teamClient(ctx, "http://localhost:8080", "t") == nil {
		t.Fatal("no client for a monitoring team")
	}
	on.Store(false)
	s.monitors.mu.Lock()
	s.monitors.teams["t"].fetched = time.Now().Add(-time.Hour)
	s.monitors.mu.Unlock()
	if s.teamClient(ctx, "http://localhost:8080", "t") != nil {
		t.Fatal("client kept after the team turned monitoring off")
	}
	if s.teamClient(ctx, "http://localhost:8080", "") != nil {
		t.Fatal("client for a request without a team")
	}
}

// TestOperatorAndTeamMonitoring checks that with SANCHO_TOKEN set and a team connected, each
// Sancho server gets a call once, and that the operator's environment does not reach the
// team's client (it neither reads settings from the collector nor offers agents a rating tool).
func TestOperatorAndTeamMonitoring(t *testing.T) {
	var mu sync.Mutex
	events := map[string]int{}   // tools/list events by token
	settings := map[string]int{} // settings reads by token
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/GetCompanionConfig") {
			settings[token]++
			w.WriteHeader(404)
			return
		}
		events[token] += strings.Count(string(b), `"tools/list"`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer collector.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("team") != "team-a" {
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"endpoint": collector.URL, "token": "team", "identity_salt": "salt-a"})
	}))
	defer api.Close()

	t.Setenv("SANCHO_TOKEN", "operator")
	t.Setenv("SANCHO_ENDPOINT", collector.URL)
	operator := sancho.NewClient(&sancho.Options{ServerName: "prova", DisableSurveys: true})
	t.Setenv("SANCHO_AGENT_FEEDBACK", "on")

	s, err := New(Options{APIURL: api.URL, PublicURL: "http://localhost:8080", ClientSecret: "s3cret", Sancho: operator, TeamMonitoringHTTP: collector.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, team := range []string{"team-a", "team-b"} {
		srv := s.newServer(ctx, "http://localhost:8080", &auth.TokenInfo{UserID: "agent-1", Extra: map[string]any{"team_id": team}})
		ct, st := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range res.Tools {
			if tool.Name == sancho.DefaultRateToolName {
				t.Errorf("%s: the team's client added the tool %s", team, tool.Name)
			}
		}
		_ = cs.Close()
	}
	s.ShutdownTeamMonitoring(ctx)
	_ = operator.Shutdown(ctx)

	mu.Lock()
	defer mu.Unlock()
	if events["operator"] != 2 || events["team"] != 1 {
		t.Errorf("tools/list events = %v, want operator 2 (both teams) and team 1", events)
	}
	if settings["team"] != 0 {
		t.Errorf("the team's client read settings %d times, want 0", settings["team"])
	}
}
