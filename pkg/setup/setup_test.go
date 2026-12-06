package setup

import (
	"os"
	"strings"
	"testing"
)

func TestSkillMatchesRepositoryCopy(t *testing.T) {
	b, err := os.ReadFile("../../skills/prova/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != Skill() {
		t.Fatal("skills/prova/SKILL.md differs from pkg/setup/SKILL.md; copy one over the other")
	}
}

func TestPrompt(t *testing.T) {
	p := Prompt("https://acme.example.com/", "https://acme.example.com/mcp", "prova_agt_secret")
	for _, want := range []string{"MCP URL: https://acme.example.com/mcp", "PROVA_TOKEN", "https://acme.example.com/setup/skill.md", "5. If the current branch"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "prova_agt_secret") {
		t.Error("prompt contains the token")
	}
	oauth := Prompt("https://x", "https://x/mcp", "")
	if strings.Contains(oauth, "PROVA_TOKEN") || !strings.Contains(oauth, "OAuth") || !strings.Contains(oauth, "4. If the current branch") {
		t.Errorf("OAuth prompt:\n%s", oauth)
	}
}

func TestPromptPerClient(t *testing.T) {
	for client, want := range map[string]string{
		ClientClaudeCode: "claude mcp add --transport http --scope project prova https://x/mcp --header 'Authorization: Bearer ${PROVA_TOKEN}'",
		ClientCodex:      "codex mcp add prova --url https://x/mcp --bearer-token-env-var PROVA_TOKEN",
		ClientCursor:     `"Authorization": "Bearer ${env:PROVA_TOKEN}"`,
		"":               "your client's own syntax",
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
