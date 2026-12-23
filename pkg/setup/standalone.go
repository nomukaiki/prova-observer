package setup

import (
	_ "embed"
	"strings"
	"text/template"
)

// Applications without a repository (ADR 0055): the agent works in a conversation or a design
// tool, perhaps with no files at all, and people review its proofs in Prova alone.

//go:embed standalone-prompt.md.tmpl
var standalonePromptSrc string

var standalonePromptTmpl = template.Must(template.New("standalone-prompt").Parse(standalonePromptSrc))

// StandaloneRule is the standing rule for an application without a repository, short enough
// for a project's instructions or an agent's memory.
func StandaloneRule(app, appID string) string {
	return `Prova proofs for "` + app + `" (application id ` + appID + `): a change to what people see is not finished until I approve its Prova proof. ` +
		`Publish one with app set to "` + appID + `", a version name, screenshots and a link I can open, then give me the proof's link. ` +
		`There is no repository, so no commits or pull requests. At the start of a conversation, call list_proofs with this app and review "changes_requested", then "rejected", ` +
		`and answer each proof that no newer one replaces with a new proof that supersedes it.`
}

// StandalonePrompt returns the prompt the setup card offers for an application without a
// repository, for an agent that already has Prova's MCP server.
func StandalonePrompt(publicURL, app, appID string) string {
	var b strings.Builder
	_ = standalonePromptTmpl.Execute(&b, struct{ PublicURL, App, AppID, Rule string }{
		strings.TrimSuffix(publicURL, "/"), app, appID, StandaloneRule(app, appID)})
	return b.String()
}
