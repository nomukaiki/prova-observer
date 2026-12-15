package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The standing rule setup adds to a repository's agent instructions (CLAUDE.md, and
// AGENTS.md when the repository has one), between markers so it can be found and updated.
const (
	RuleStart = "<!-- prova:rule -->"
	RuleEnd   = "<!-- /prova:rule -->"
	Rule      = "Any change that affects UI or user-visible behaviour is not ready until a Prova proof is published and linked in the PR, with a Proof section in the PR description (proof links, screenshots and video)."
	// WorkflowRule makes agents follow the team's pull request workflow (ADR 0038).
	WorkflowRule = "Before opening a pull request, ask Prova for the PR workflow (get_workflow) and follow its instructions. Under draft workflows, open a draft, push feedback rounds to the draft, and never mark it ready or merge it yourself unless the instructions say so."
)

// RuleBlock is the text between and including the markers.
func RuleBlock() string {
	return RuleStart + "\n## Proofs\n\n" + Rule + " Use the prova skill.\n\n" + WorkflowRule + "\n" + RuleEnd + "\n"
}

// AddRule returns content with the rule block: unchanged when the current block is already
// there, the old block replaced when it differs, otherwise appended after a blank line.
// changed reports whether the result differs from content.
func AddRule(content string) (string, bool) {
	block := RuleBlock()
	if i := strings.Index(content, RuleStart); i >= 0 {
		if j := strings.Index(content[i:], RuleEnd); j >= 0 {
			end := i + j + len(RuleEnd)
			if end < len(content) && content[end] == '\n' {
				end++
			}
			out := content[:i] + block + content[end:]
			return out, out != content
		}
	}
	if content == "" {
		return block, true
	}
	switch {
	case strings.HasSuffix(content, "\n\n"):
		return content + block, true
	case strings.HasSuffix(content, "\n"):
		return content + "\n" + block, true
	}
	return content + "\n\n" + block, true
}

// importsAgents reports whether a CLAUDE.md only defers to AGENTS.md (an "@AGENTS.md"
// import line), in which case the rule in AGENTS.md already reaches Claude.
func importsAgents(claude string) bool {
	for _, l := range strings.Split(claude, "\n") {
		if strings.TrimSpace(l) == "@AGENTS.md" {
			return true
		}
	}
	return false
}

// WriteRule adds the rule to dir/CLAUDE.md (creating it) and to dir/AGENTS.md when that
// exists. A CLAUDE.md that imports AGENTS.md is left alone, since the rule reaches it
// through the import. Running it again changes nothing. It returns the files it wrote.
func WriteRule(dir string) ([]string, error) {
	read := func(name string) (string, bool, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return string(b), err == nil, err
	}
	agents, hasAgents, err := read("AGENTS.md")
	if err != nil {
		return nil, err
	}
	claude, _, err := read("CLAUDE.md")
	if err != nil {
		return nil, err
	}
	targets := map[string]string{}
	if hasAgents {
		targets["AGENTS.md"] = agents
	}
	if !(hasAgents && importsAgents(claude) && !strings.Contains(claude, RuleStart)) {
		targets["CLAUDE.md"] = claude
	}
	var wrote []string
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		old, ok := targets[name]
		if !ok {
			continue
		}
		out, changed := AddRule(old)
		if !changed {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(out), 0o644); err != nil {
			return wrote, err
		}
		wrote = append(wrote, name)
	}
	return wrote, nil
}

// ProofSectionHeading starts the Proof section agents put in pull request descriptions
// (ADR 0016). The MCP server's pull_request_section and get_pull_request_section use it.
const ProofSectionHeading = "## Proof"

// PRProofSection is an example of the Proof section, for onboarding screens and docs. The
// real section comes from set_proof_status (pull_request_section) or
// get_pull_request_section, with the team's proofs and embed links.
func PRProofSection() string {
	return ProofSectionHeading + `

### ✅ [Saving settings shows a confirmation](https://prova.example.com/proofs/…)

**passed** · ran [in preview](https://pr-42.preview.example.com) · commit ` + "`1a2b3c4`" + `

The confirmation banner appeared and the new name was kept after a reload.

**Step 2: Click Save · Confirmation banner**

![Step 2: Click Save · Confirmation banner](https://prova.example.com/embed/…/….png)

▶️ [Video: Walkthrough](https://prova.example.com/embed/…/….mp4) (3.1 MB)

_1 more evidence item is in [Prova](https://prova.example.com/proofs/…)._
`
}
