// Package setup renders the onboarding material agents fetch: the setup prompt shown in
// the Add MCP client dialog (and served at /setup/prompt.md), the drop-in skill
// (/setup/skill.md, identical to skills/prova/SKILL.md and the Claude Code plugin's copy in
// plugins/prova) and the standing rule for CLAUDE.md and AGENTS.md (rule.go).
package setup

import (
	_ "embed"
	"strings"
	"text/template"
)

//go:embed SKILL.md
var skill string

//go:embed pr-workflow.md
var prWorkflowGuide string

// PRWorkflowGuide is how to make a repository's GitHub Actions follow the PR_WORKFLOW
// variable Prova writes (ADR 0038), served at /setup/pr-workflow.md.
func PRWorkflowGuide() string { return prWorkflowGuide }

// CIPrompt is a prompt for a coding agent that makes the repository's CI follow the PR
// workflow, shown next to the setting.
func CIPrompt(publicURL string) string {
	return "Make this repository's GitHub Actions follow the Prova PR workflow (the PR_WORKFLOW repository variable): follow " +
		strings.TrimSuffix(publicURL, "/") + "/setup/pr-workflow.md. Open the change as a pull request; it changes .github/workflows, so a person merges it."
}

//go:embed prompt.md.tmpl
var promptSrc string

var promptTmpl = template.Must(template.New("prompt").Parse(promptSrc))

//go:embed agent-prompt.md.tmpl
var agentPromptSrc string

var agentPromptTmpl = template.Must(template.New("agent-prompt").Parse(agentPromptSrc))

// Skill returns the drop-in agent skill.
func Skill() string { return skill }

// Options select the setup prompt's variant.
type Options struct {
	PublicURL string
	MCPURL    string
	// Token: the agent authenticates with an agent token read from the PROVA_TOKEN
	// environment variable. Without it the prompt tells the agent to sign in with OAuth.
	Token bool
	// Client tailors the configuration step: one of the Client* values, or "" for any
	// MCP client. Use ClientFromName to pick it from an agent's name.
	Client string
	// PluginMCPURL is the MCP URL the Claude Code plugin uses unless its option is changed.
	// Empty means DefaultPluginMCPURL. When MCPURL differs, the prompt says to set the option.
	PluginMCPURL string
	// PluginMarketplace is where the Claude Code plugin is installed from. Empty means
	// DefaultPluginMarketplace.
	PluginMarketplace string
}

// The Claude Code plugin (plugins/prova in this repository) and its defaults.
const (
	DefaultPluginMarketplace = "nomukaiki/prova-observer"
	DefaultPluginMCPURL      = "https://app.prova.observer/mcp"
)

type promptData struct {
	Options
	RuleBlock string
}

// MCP clients the prompt has exact configuration steps for.
const (
	ClientClaudeCode = "claude-code"
	ClientCodex      = "codex"
	ClientCursor     = "cursor"
	ClientGemini     = "gemini-cli"
	ClientCopilot    = "copilot"
)

// KnownClient reports whether c is "" (any MCP client) or one of the Client* values.
func KnownClient(c string) bool {
	switch c {
	case "", ClientClaudeCode, ClientCodex, ClientCursor, ClientGemini, ClientCopilot:
		return true
	}
	return false
}

// ClientFromName guesses the MCP client from the name a person gave the agent, such as
// "Claude Code" or "Cursor (laptop)". It returns "" when the name names none it knows.
func ClientFromName(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "claude"):
		return ClientClaudeCode
	case strings.Contains(n, "codex"):
		return ClientCodex
	case strings.Contains(n, "cursor"):
		return ClientCursor
	case strings.Contains(n, "gemini"):
		return ClientGemini
	case strings.Contains(n, "copilot"):
		return ClientCopilot
	}
	return ""
}

// Render returns the setup prompt. It never contains a secret: an agent token is shown to
// the person separately and reaches the agent through the PROVA_TOKEN environment
// variable, so it does not end up in the agent's transcript.
func Render(o Options) string {
	var b strings.Builder
	o.PublicURL = strings.TrimSuffix(o.PublicURL, "/")
	if o.PluginMCPURL == "" {
		o.PluginMCPURL = DefaultPluginMCPURL
	}
	if o.PluginMarketplace == "" {
		o.PluginMarketplace = DefaultPluginMarketplace
	}
	_ = promptTmpl.Execute(&b, promptData{Options: o, RuleBlock: strings.TrimSuffix(RuleBlock(), "\n")})
	return b.String()
}

// Prompt returns the setup prompt for any MCP client. A non-empty token selects the
// token variant; the token itself is never included (see Render).
func Prompt(publicURL, mcpURL, token string) string {
	return Render(Options{PublicURL: publicURL, MCPURL: mcpURL, Token: token != ""})
}

// AgentPrompt returns the prompt an application's setup card offers to copy into a coding
// agent that already has Prova's MCP server (connected from Settings). The agent connects
// the repository to the application, adds the rule block and AppHint's line to CLAUDE.md /
// AGENTS.md, and learns how to publish proofs on pull requests (ADR 0020).
func AgentPrompt(publicURL, app, appID string) string {
	return AgentPromptWorkflow(publicURL, app, appID, "")
}

// WorkflowInstructions tells agents what a pull request workflow's step choices mean for
// them (ADR 0038): openAs "ready" or "draft", readyBy "user" or "agent" (drafts), mergeBy
// "user" or "auto". Unknown choices read as the default, ready for review.
func WorkflowInstructions(openAs, readyBy, mergeBy string) string {
	var b strings.Builder
	if openAs == "draft" {
		b.WriteString("Open the pull request as a draft. Drafts run no CI, so run the checks and the build locally, publish proofs from your machine, and push each feedback round to the draft. ")
		if readyBy == "agent" {
			b.WriteString("Mark it ready for review yourself once its proof is approved in Prova (get_proof shows the review), never before; that runs full CI. ")
		} else {
			b.WriteString("Never mark it ready for review yourself: a person does, which runs full CI. ")
		}
	} else {
		b.WriteString("Open the pull request ready for review, as usual. CI runs on every push. ")
	}
	if mergeBy == "auto" {
		b.WriteString("Never merge it yourself: it merges by itself once every check on its latest commit has passed.")
	} else {
		b.WriteString("Never merge it yourself: a person merges it.")
	}
	return b.String()
}

// AgentPromptWorkflow is AgentPrompt that also names the application's PR workflow and
// what it means (workflow: its name and WorkflowInstructions; "" leaves it out) (ADR 0038).
func AgentPromptWorkflow(publicURL, app, appID, workflow string) string {
	var b strings.Builder
	_ = agentPromptTmpl.Execute(&b, struct {
		PublicURL, App, AppID, AppHint, RuleBlock, Workflow string
	}{strings.TrimSuffix(publicURL, "/"), app, appID, AppHint(app, appID), strings.TrimSuffix(RuleBlock(), "\n"), workflow})
	return b.String()
}

// AppHint is the line under the rule block naming the repository's application. Proofs name
// the app by id, so they reach it from any repository and after the app is renamed.
func AppHint(app, appID string) string {
	return `Prova app for this repository: "` + app + `" (id ` + appID + `). Set app to "` + appID + `" on proofs.`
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
