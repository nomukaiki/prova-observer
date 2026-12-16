package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestCatalog checks that every tool's schema builds and the catalog is complete.
func TestCatalog(t *testing.T) {
	s, err := New(Options{APIURL: "http://api", PublicURL: "http://localhost:8080", ClientSecret: "x"})
	if err != nil {
		t.Fatal(err)
	}
	srv := s.newServer(context.Background(), "http://localhost:8080", nil)
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	info := cs.InitializeResult().ServerInfo
	if info.WebsiteURL != "http://localhost:8080" || len(info.Icons) == 0 || info.Icons[0].Source != "http://localhost:8080/logo.svg" {
		t.Errorf("serverInfo = %+v, want the team's site and Prova's mark as icons", info)
	}
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"create_proof", "update_proof", "set_proof_status", "add_evidence", "start_upload", "set_video_markers", "get_upload_status", "link_pull_request", "list_proofs", "get_proof", "get_pull_request_section", "connect_repository", "get_workflow", "list_repositories", "list_comments", "reply_to_comment", "resolve_comment", "add_comment"}
	got := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		got[tool.Name] = tool
	}
	for _, name := range want {
		if got[name] == nil {
			t.Errorf("missing tool %s", name)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d tools, want %d", len(got), len(want))
	}
	if !strings.Contains(string(mustJSON(t, got["link_pull_request"].InputSchema)), `"repository"`) {
		t.Error("link_pull_request schema lacks embedded pull request fields")
	}
}

// TestExchangeCached checks that the client's token is exchanged once and never sent to the API.
func TestExchangeCached(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		id, secret, _ := r.BasicAuth()
		if r.URL.Path != "/oauth/token" || id != "prova-mcp" || secret != "s3cret" || r.FormValue("subject_token") != "prova_agt_x" || r.FormValue("resource") != "http://localhost:8080/api" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"pat_api","expires_in":900,"scope":"proofs:read proofs:write","agent_id":"a1","team_id":"t1"}`))
	}))
	defer api.Close()
	s, _ := New(Options{APIURL: api.URL, PublicURL: "http://localhost:8080", ClientSecret: "s3cret"})
	for range 3 {
		ti, err := s.verify(context.Background(), "http://localhost:8080", "prova_agt_x")
		if err != nil {
			t.Fatal(err)
		}
		if ti.Extra["api_token"] != "pat_api" || ti.UserID != "a1" || ti.Extra["team_id"] != "t1" {
			t.Fatalf("token info %+v", ti)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("exchanged %d times, want 1", calls.Load())
	}
	if _, err := s.verify(context.Background(), "http://localhost:8080", "wrong"); err == nil {
		t.Fatal("invalid token accepted")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
