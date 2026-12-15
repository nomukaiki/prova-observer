package setup

import (
	"os"
	"strings"
	"testing"
)

func TestSkillMatchesRepositoryCopies(t *testing.T) {
	for _, path := range []string{"skills/prova/SKILL.md", "plugins/prova/skills/prova/SKILL.md"} {
		b, err := os.ReadFile("../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != Skill() {
			t.Errorf("%s differs from pkg/setup/SKILL.md; copy pkg/setup/SKILL.md over it", path)
		}
	}
}

func TestSkillTriggersOnWork(t *testing.T) {
	desc := strings.SplitN(strings.SplitN(Skill(), "description: ", 2)[1], "\n", 2)[0]
	for _, want := range []string{"UI", "pages", "routes", "screens", "user-visible", "before opening or reporting a PR as ready"} {
		if !strings.Contains(desc, want) {
			t.Errorf("skill description lacks %q: %s", want, desc)
		}
	}
	for _, want := range []string{"tools/call", "MCP-Protocol-Version", "PROVA_TOKEN", "Never ask for the token"} {
		if !strings.Contains(Skill(), want) {
			t.Errorf("skill lacks the HTTP fallback (%q)", want)
		}
	}
}

func TestPromptClaudeCodePlugin(t *testing.T) {
	p := Render(Options{PublicURL: "https://app.prova.observer", MCPURL: DefaultPluginMCPURL, Token: true, Client: ClientClaudeCode})
	for _, want := range []string{
		"claude plugin marketplace add nomukaiki/prova-observer",
		"claude plugin install prova@prova --scope project",
		".claude/skills/prova/SKILL.md",
		RuleStart, Rule, RuleEnd, "AGENTS.md",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "Configure options") || strings.Contains(p, " skills/prova/SKILL.md") {
		t.Errorf("default deployment prompt:\n%s", p)
	}
	self := Render(Options{PublicURL: "https://prova.example.com", MCPURL: "https://prova.example.com/mcp", Token: true, Client: ClientClaudeCode})
	if !strings.Contains(self, `"Prova MCP server" option to https://prova.example.com/mcp`) {
		t.Errorf("self-hosted prompt does not set the plugin's MCP URL:\n%s", self)
	}
	other := Render(Options{PublicURL: "https://x", MCPURL: "https://x/mcp", Token: true})
	if strings.Contains(other, "claude plugin") || !strings.Contains(other, ".agents/skills/prova/SKILL.md") || !strings.Contains(other, Rule) {
		t.Errorf("generic prompt:\n%s", other)
	}
}

func TestPrompt(t *testing.T) {
	p := Prompt("https://acme.example.com/", "https://acme.example.com/mcp", "prova_agt_secret")
	for _, want := range []string{"MCP server: https://acme.example.com/mcp", "PROVA_TOKEN", "https://acme.example.com/setup/skill.md", "3. Call list_repositories"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "prova_agt_secret") {
		t.Error("prompt contains the token")
	}
	oauth := Prompt("https://x", "https://x/mcp", "")
	if strings.Contains(oauth, "PROVA_TOKEN") || !strings.Contains(oauth, "OAuth") {
		t.Errorf("OAuth prompt:\n%s", oauth)
	}
}

func TestPromptPerClient(t *testing.T) {
	for client, want := range map[string]string{
		ClientClaudeCode: "claude mcp add --transport http --scope project prova https://x/mcp --header 'Authorization: Bearer ${PROVA_TOKEN}'",
		ClientCodex:      "codex mcp add prova --url https://x/mcp --bearer-token-env-var PROVA_TOKEN",
		ClientCursor:     `"Authorization": "Bearer ${env:PROVA_TOKEN}"`,
		"":               "use your client's configuration and its syntax for environment variables",
	} {
		p := Render(Options{PublicURL: "https://x", MCPURL: "https://x/mcp", Token: true, Client: client})
		if !strings.Contains(p, want) {
			t.Errorf("client %q: prompt lacks %q:\n%s", client, want, p)
		}
	}
}

func TestClientFromName(t *testing.T) {
	for name, want := range map[string]string{"Claude Code": ClientClaudeCode, "claude": ClientClaudeCode, "Codex CLI": ClientCodex, "Cursor (laptop)": ClientCursor, "Aider": ""} {
		if got := ClientFromName(name); got != want {
			t.Errorf("ClientFromName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestPromptOAuthPerClient(t *testing.T) {
	for client, want := range map[string]string{
		ClientClaudeCode: "claude mcp login plugin:prova:prova",
		ClientCodex:      "codex mcp add prova --url https://x/mcp && codex mcp login prova",
		ClientCursor:     `"prova": { "url": "https://x/mcp" }`,
		ClientGemini:     "/mcp auth prova",
		ClientCopilot:    `code --add-mcp '{"name":"prova","type":"http","url":"https://x/mcp"}'`,
		"":               "it asks me to sign in the first time",
	} {
		p := Render(Options{PublicURL: "https://x", MCPURL: "https://x/mcp", Client: client})
		if !strings.Contains(p, want) {
			t.Errorf("client %q: prompt lacks %q:\n%s", client, want, p)
		}
		if strings.Contains(p, "PROVA_TOKEN") {
			t.Errorf("client %q: OAuth prompt mentions PROVA_TOKEN:\n%s", client, p)
		}
	}
	// With a token, Claude Code adds its own server next to the plugin's (OAuth) one.
	p := Render(Options{PublicURL: "https://x", MCPURL: "https://x/mcp", Token: true, Client: ClientClaudeCode})
	if strings.Contains(p, "mcp login") {
		t.Errorf("token prompt asks to sign in:\n%s", p)
	}
}

func TestKnownClient(t *testing.T) {
	for _, c := range []string{"", ClientClaudeCode, ClientCodex, ClientCursor, ClientGemini, ClientCopilot} {
		if !KnownClient(c) {
			t.Errorf("KnownClient(%q) = false", c)
		}
	}
	if KnownClient("aider") {
		t.Error("KnownClient(aider) = true")
	}
}

func TestAgentPrompt(t *testing.T) {
	id := "01a26465-de3c-78f6-bb1f-a6904456770f"
	p := AgentPrompt("https://prova.example.com/", "Shop", id)
	for _, want := range []string{
		`application "Shop" (id ` + id + `)`,
		`connect_repository with repository set to this repository's OWNER/REPO`,
		`application set to "` + id + `"`,
		"https://prova.example.com/settings?add=mcp",
		"https://prova.example.com/setup/skill.md",
		RuleStart, RuleEnd, Rule,
		AppHint("Shop", id),
		`with app set to "` + id + `"`,
		`"## Proof" section`,
		"get_pull_request_section",
		"Always add it, even when Prova also comments",
		"call get_workflow", WorkflowRule,
		"leave .github/workflows and repository variables as they are unless I ask",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "PROVA_TOKEN") || strings.Contains(p, "prova_agt_") {
		t.Error("prompt mentions a token")
	}
	if strings.Contains(p, "Today it is") {
		t.Error("prompt names a workflow it was not given")
	}
	sum := `"Draft" (PR_WORKFLOW=draft): ` + WorkflowInstructions("draft", "user", "user")
	if d := AgentPromptWorkflow("https://prova.example.com", "Shop", id, sum); !strings.Contains(d, "Today it is "+sum+" Setting Prova up") {
		t.Errorf("draft prompt:\n%s", d)
	}
}

func TestWorkflowInstructions(t *testing.T) {
	for _, c := range []struct {
		open, ready, merge string
		want, not          []string
	}{
		{"ready", "", "user", []string{"ready for review, as usual", "a person merges it"}, []string{"draft", "merges by itself"}},
		{"ready", "", "auto", []string{"ready for review, as usual", "merges by itself once every check"}, []string{"a person merges"}},
		{"draft", "user", "user", []string{"as a draft", "Never mark it ready for review yourself", "a person merges it"}, []string{"once its proof is approved"}},
		{"draft", "agent", "auto", []string{"as a draft", "Mark it ready for review yourself once its proof is approved", "merges by itself"}, []string{"a person does"}},
	} {
		got := WorkflowInstructions(c.open, c.ready, c.merge)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s/%s/%s lacks %q: %s", c.open, c.ready, c.merge, w, got)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s/%s/%s has %q: %s", c.open, c.ready, c.merge, n, got)
			}
		}
	}
}
