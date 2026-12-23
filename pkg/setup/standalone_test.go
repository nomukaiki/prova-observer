package setup

import (
	"strings"
	"testing"
)

func TestStandalonePrompt(t *testing.T) {
	id := "01a2a42c-21b0-7436-a0a0-2aae26c82ec7"
	p := StandalonePrompt("https://prova.example.com/", "example.com", id)
	for _, want := range []string{
		`"example.com" (Prova application id ` + id + `)`, "no git repository", StandaloneRule("example.com", id),
		"https://prova.example.com/settings?add=mcp", `app "` + id + `"`, "supersedes", "wait_for_review", "set the proof to blocked", "connect_repository",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	for _, not := range []string{"git remote", "get_workflow", "## Proof", "Commit it", "PROVA_TOKEN"} {
		if strings.Contains(p, not) {
			t.Errorf("prompt mentions %q:\n%s", not, p)
		}
	}
}
