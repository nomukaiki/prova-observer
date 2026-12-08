package proofcheck

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The Claude Code plugin's hook (a shell script) must apply the same rules as this package.
const hookScript = "../../plugins/prova/hooks/proof-check.sh"

func TestHookDefaultsMatchPackage(t *testing.T) {
	b, err := os.ReadFile(hookScript)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	start := strings.Index(s, "<<'PATHS'\n")
	end := strings.Index(s, "\nPATHS\n")
	if start < 0 || end < start {
		t.Fatal("no PATHS block in the hook")
	}
	got := lines(s[start+len("<<'PATHS'\n") : end])
	if !reflect.DeepEqual(got, DefaultUIPaths()) {
		t.Errorf("hook default UI paths differ from default-ui-paths.txt:\n%v\n%v", got, DefaultUIPaths())
	}
}

type hookRepo struct {
	t   *testing.T
	dir string
}

func (r hookRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r hookRepo) write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// newHookRepo makes a repository whose origin/main has one commit and whose branch adds
// the given files in a second commit.
func newHookRepo(t *testing.T, files ...string) hookRepo {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	r := hookRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("remote", "add", "origin", "git@github.com:acme/shop.git")
	r.write("README.md", "shop\n")
	r.git("add", ".")
	r.git("commit", "-qm", "init")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("checkout", "-qb", "feature")
	for _, f := range files {
		r.write(f, "x\n")
	}
	r.git("add", ".")
	r.git("commit", "-qm", "change")
	return r
}

type hookOutput struct {
	HookSpecificOutput struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
		AdditionalContext        string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

func runHook(t *testing.T, input map[string]any, env ...string) (hookOutput, string) {
	t.Helper()
	// Claude Code sends JSON.stringify output, which (unlike encoding/json) leaves & < > as is.
	var in strings.Builder
	enc := json.NewEncoder(&in)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(input)
	abs, _ := filepath.Abs(hookScript)
	cmd := exec.Command("sh", abs)
	cmd.Dir = t.TempDir() // like a cloud session, the hook does not start in the repository
	cmd.Stdin = strings.NewReader(in.String())
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}, env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("hook failed: %v\n%s", err, out)
	}
	var o hookOutput
	if s := strings.TrimSpace(string(out)); s != "" {
		if err := json.Unmarshal(out, &o); err != nil {
			t.Fatalf("hook output is not JSON: %v\n%s", err, out)
		}
	}
	return o, string(out)
}

func bash(dir, command string) map[string]any {
	return map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "cwd": dir, "tool_input": map[string]any{"command": command}}
}

func TestHookRemindsWhenUIChangedWithoutProof(t *testing.T) {
	r := newHookRepo(t, "web/src/pages/Checkout.tsx", "pkg/api/x.go")
	o, raw := runHook(t, bash(r.dir, "gh pr create --title Checkout --body 'New checkout'"))
	h := o.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "" || !strings.Contains(h.AdditionalContext, "web/src/pages/Checkout.tsx") {
		t.Fatalf("want a reminder, got %s", raw)
	}
	if strings.Contains(h.AdditionalContext, "x.go") || !strings.Contains(h.AdditionalContext, r.git("rev-parse", "--short=7", "HEAD")) {
		t.Errorf("reminder: %s", h.AdditionalContext)
	}
}

func TestHookFindsRepositoryFromCd(t *testing.T) {
	r := newHookRepo(t, "app/views/orders/show.html.erb")
	in := bash(t.TempDir(), "cd "+r.dir+" && gh pr create --fill")
	if o, raw := runHook(t, in); !strings.Contains(o.HookSpecificOutput.AdditionalContext, "show.html.erb") {
		t.Fatalf("want a reminder, got %s", raw)
	}
}

func TestHookQuiet(t *testing.T) {
	r := newHookRepo(t, "web/src/App.tsx")
	backend := newHookRepo(t, "pkg/api/x.go", "web/src/App.test.tsx")
	for name, tc := range map[string]struct {
		in  map[string]any
		env []string
	}{
		"other command":        {in: bash(r.dir, "go test ./...")},
		"other tool":           {in: map[string]any{"tool_name": "Edit", "cwd": r.dir, "tool_input": map[string]any{"file_path": "gh pr create"}}},
		"no UI paths changed":  {in: bash(backend.dir, "gh pr create --fill")},
		"not a repository":     {in: bash(t.TempDir(), "gh pr create --fill")},
		"proof linked in body": {in: bash(r.dir, "gh pr create --body 'Proof: https://app.prova.observer/proofs/01a256af-49f3-7e22-9d07-204245d0eaac'")},
		"off in plugin option": {in: bash(r.dir, "gh pr create --fill"), env: []string{"CLAUDE_PLUGIN_OPTION_PROOF_CHECK=off"}},
	} {
		if _, raw := runHook(t, tc.in, tc.env...); strings.TrimSpace(raw) != "" {
			t.Errorf("%s: want no output, got %s", name, raw)
		}
	}
}

func TestHookBlocks(t *testing.T) {
	r := newHookRepo(t, "web/src/App.tsx")
	// Plugin option.
	o, raw := runHook(t, bash(r.dir, "gh pr ready 12"), "CLAUDE_PLUGIN_OPTION_PROOF_CHECK=block")
	if o.HookSpecificOutput.PermissionDecision != "deny" || !strings.Contains(o.HookSpecificOutput.PermissionDecisionReason, "web/src/App.tsx") {
		t.Fatalf("want deny, got %s", raw)
	}
	// GitHub MCP server's create_pull_request.
	mcp := map[string]any{"tool_name": "mcp__github__create_pull_request", "cwd": r.dir, "tool_input": map[string]any{"owner": "acme", "repo": "shop", "title": "x", "body": "no proof"}}
	if o, raw := runHook(t, mcp, "CLAUDE_PLUGIN_OPTION_PROOF_CHECK=block"); o.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("MCP: want deny, got %s", raw)
	}
	// .prova.yml wins over the plugin option.
	r.write(".prova.yml", "proof_check: block\n")
	if o, raw := runHook(t, bash(r.dir, "gh pr create --fill"), "CLAUDE_PLUGIN_OPTION_PROOF_CHECK=remind"); o.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf(".prova.yml block: got %s", raw)
	}
	r.write(".prova.yml", "proof_check: off\n")
	if _, raw := runHook(t, bash(r.dir, "gh pr create --fill"), "CLAUDE_PLUGIN_OPTION_PROOF_CHECK=block"); strings.TrimSpace(raw) != "" {
		t.Fatalf(".prova.yml off: got %s", raw)
	}
}

func TestHookAsksProvaForAProofAtHead(t *testing.T) {
	r := newHookRepo(t, "web/src/App.tsx")
	head := r.git("rev-parse", "HEAD")
	var gotAuth, gotBody string
	proofs := `{}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/prova.v1.ProofService/ListProofs" {
			http.NotFound(w, req)
			return
		}
		gotAuth = req.Header.Get("Authorization")
		b, _ := io.ReadAll(req.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, proofs)
	}))
	defer srv.Close()
	env := []string{"PROVA_TOKEN=prova_agt_test", "PROVA_URL=" + srv.URL, "CLAUDE_PLUGIN_OPTION_PROOF_CHECK=block"}

	if o, raw := runHook(t, bash(r.dir, "gh pr create --fill"), env...); o.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("no proofs: want deny, got %s", raw)
	}
	if gotAuth != "Bearer prova_agt_test" || !strings.Contains(gotBody, `"repository":"acme/shop"`) {
		t.Errorf("request: auth %q body %s", gotAuth, gotBody)
	}

	proofs = `{"proofs":[{"id":"1","commitSha":"0000000"}]}`
	if o, _ := runHook(t, bash(r.dir, "gh pr create --fill"), env...); o.HookSpecificOutput.PermissionDecision != "deny" {
		t.Error("proof at another commit counted")
	}
	proofs = `{"proofs":[{"id":"1","commitSha":"0000000"},{"id":"2","commitSha":"` + head + `"}]}`
	if _, raw := runHook(t, bash(r.dir, "gh pr create --fill"), env...); strings.TrimSpace(raw) != "" {
		t.Errorf("proof at HEAD: want no output, got %s", raw)
	}
	// The plugin's MCP URL option gives the deployment when PROVA_URL is unset.
	gotAuth = ""
	_, _ = runHook(t, bash(r.dir, "gh pr create --fill"), "PROVA_TOKEN=prova_agt_test", "CLAUDE_PLUGIN_OPTION_MCP_URL="+srv.URL+"/mcp")
	if gotAuth == "" {
		t.Error("CLAUDE_PLUGIN_OPTION_MCP_URL not used")
	}
}

func TestHookGlobsMatchPackage(t *testing.T) {
	for _, c := range globCases {
		r := newHookRepo(t, c.file)
		r.write(".prova.yml", "ui_paths:\n  - \""+c.glob+"\"\n")
		_, raw := runHook(t, bash(r.dir, "gh pr create --fill"))
		if got := strings.TrimSpace(raw) != ""; got != c.want {
			t.Errorf("hook: %q vs %q = %v, want %v", c.glob, c.file, got, c.want)
		}
	}
}
