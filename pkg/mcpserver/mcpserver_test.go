package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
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
	want := []string{"create_proof", "update_proof", "set_proof_status", "add_evidence", "start_upload", "set_video_markers", "set_video_captions", "get_upload_status", "link_pull_request", "list_proofs", "get_proof", "get_pull_request_section", "connect_repository", "get_workflow", "list_applications", "list_repositories", "request_review", "list_reviewers", "list_comments", "reply_to_comment", "resolve_comment", "add_comment",
		"review_proof", "wait_for_review", "view_evidence", "list_review_lanes", "get_review_lane", "list_review_queue",
		"list_regression_checks", "record_regression"}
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

// toolNames lists the tools and prompts a client with roles sees.
func toolNames(t *testing.T, roles []string) (map[string]bool, map[string]bool, string) {
	t.Helper()
	s, err := New(Options{APIURL: "http://api", PublicURL: "http://localhost:8080", ClientSecret: "x", FFmpeg: "off"})
	if err != nil {
		t.Fatal(err)
	}
	srv := s.newServer(context.Background(), "http://localhost:8080", &auth.TokenInfo{Extra: map[string]any{"roles": roles}})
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
	tools, prompts := map[string]bool{}, map[string]bool{}
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		tools[tool.Name] = true
	}
	pr, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pr.Prompts {
		prompts[p.Name] = true
	}
	return tools, prompts, cs.InitializeResult().Instructions
}

// TestRoles checks that each role sees only its tools (ADR 0043).
func TestRoles(t *testing.T) {
	tools, prompts, instr := toolNames(t, []string{"builder"})
	if tools["review_proof"] || tools["list_review_queue"] || !tools["list_review_lanes"] || prompts["review_proof"] || !tools["create_proof"] || !tools["wait_for_review"] || !tools["view_evidence"] || !prompts["prove_change"] {
		t.Errorf("builder sees %v %v", tools, prompts)
	}
	if strings.Contains(instr, "You review proofs") {
		t.Error("builder instructions describe reviewing")
	}
	tools, prompts, instr = toolNames(t, []string{"reviewer"})
	for _, name := range builderTools {
		if tools[name] {
			t.Errorf("reviewer sees builder tool %s", name)
		}
	}
	if !tools["review_proof"] || !tools["view_evidence"] || !tools["list_comments"] || !tools["get_proof"] || !prompts["review_proof"] || prompts["prove_change"] {
		t.Errorf("reviewer sees %v %v", tools, prompts)
	}
	if !strings.Contains(instr, "You review proofs") || strings.Contains(instr, "create_proof (with the pull request") {
		t.Errorf("reviewer instructions: %s", instr)
	}
	tools, _, _ = toolNames(t, []string{"builder", "reviewer"})
	if !tools["review_proof"] || !tools["create_proof"] {
		t.Errorf("both roles see %v", tools)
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
		_, _ = w.Write([]byte(`{"access_token":"pat_api","expires_in":900,"scope":"proofs:read proofs:write","agent_id":"a1","team_id":"t1","roles":["reviewer"]}`))
	}))
	defer api.Close()
	s, _ := New(Options{APIURL: api.URL, PublicURL: "http://localhost:8080", ClientSecret: "s3cret"})
	for range 3 {
		ti, err := s.verify(context.Background(), "http://localhost:8080", "prova_agt_x")
		if err != nil {
			t.Fatal(err)
		}
		if roles, _ := ti.Extra["roles"].([]string); ti.Extra["api_token"] != "pat_api" || ti.UserID != "a1" || ti.Extra["team_id"] != "t1" || len(roles) != 1 || roles[0] != "reviewer" {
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
