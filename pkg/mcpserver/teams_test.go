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
