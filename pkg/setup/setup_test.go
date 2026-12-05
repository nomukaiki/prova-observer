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
	p := Prompt("https://acme.example.com/", "https://acme.example.com/mcp", "prova_agt_x")
	for _, want := range []string{"MCP URL: https://acme.example.com/mcp", "Token: prova_agt_x", "https://acme.example.com/setup/skill.md", "Authorization: Bearer ${PROVA_TOKEN}"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(Prompt("https://x", "https://x/mcp", ""), "Token:") {
		t.Error("prompt without token mentions a token")
	}
}
