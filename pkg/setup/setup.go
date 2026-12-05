// Package setup renders the onboarding material agents fetch: the setup prompt shown in
// the Add MCP client dialog (and served at /setup/prompt.md) and the drop-in skill
// (/setup/skill.md, identical to skills/prova/SKILL.md in the repository).
package setup

import (
	_ "embed"
	"strings"
	"text/template"
)

//go:embed SKILL.md
var skill string

//go:embed prompt.md.tmpl
var promptSrc string

var promptTmpl = template.Must(template.New("prompt").Parse(promptSrc))

// Skill returns the drop-in agent skill.
func Skill() string { return skill }

// Prompt returns the setup prompt for a deployment. token is optional: without it the
// prompt tells the agent to sign in with OAuth.
func Prompt(publicURL, mcpURL, token string) string {
	var b strings.Builder
	_ = promptTmpl.Execute(&b, struct{ PublicURL, MCPURL, Token string }{strings.TrimSuffix(publicURL, "/"), mcpURL, token})
	return b.String()
}

// WorkflowSnippet is a GitHub Actions job step that signs in with the job's OIDC token.
func WorkflowSnippet(publicURL string) string {
	return `permissions:
  id-token: write   # lets the job prove its identity to Prova; no secret needed
  contents: read

steps:
  - name: Publish proofs to Prova
    env:
      PROVA_URL: ` + strings.TrimSuffix(publicURL, "/") + `
    run: |
      go run github.com/nomukaiki/prova-observer/cmd/prova@latest login --github-oidc
      go run github.com/nomukaiki/prova-observer/cmd/prova@latest proof create --file proof.json
`
}
