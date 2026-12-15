package github

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// Marker identifies Prova's comment on a pull request.
const Marker = "<!-- prova:summary -->"

// ProofRow is one line of the summary table.
type ProofRow struct {
	Title       string
	Status      string // draft, passed, failed, blocked
	Environment string // local, preview, ci
	PreviewURL  string
	Evidence    int
	Sensitive   bool
	URL         string
	Author      string
}

var statusIcon = map[string]string{"passed": "✅ passed", "failed": "❌ failed", "blocked": "⛔ blocked", "draft": "📝 draft"}

func cell(s string) string {
	s = HideEmails(s)
	return strings.NewReplacer("|", "\\|", "\n", " ", "\r", " ", "<", "&lt;", ">", "&gt;").Replace(s)
}

// RenderComment renders the summary. It never embeds evidence: comments on public
// repositories are public, while Prova links require sign-in.
func RenderComment(prURL string, rows []ProofRow) string {
	var b strings.Builder
	b.WriteString(Marker + "\n")
	passed, failed := 0, 0
	for _, r := range rows {
		switch r.Status {
		case "passed":
			passed++
		case "failed":
			failed++
		}
	}
	fmt.Fprintf(&b, "### Prova: %d proof%s", len(rows), plural(len(rows)))
	if len(rows) > 0 {
		fmt.Fprintf(&b, " (%d passed, %d failed)", passed, failed)
	}
	b.WriteString("\n\n")
	if len(rows) == 0 {
		b.WriteString("No proofs are linked to this pull request any more.\n")
		return b.String()
	}
	b.WriteString("| Status | Proof | Ran in | Evidence | Data |\n|---|---|---|---|---|\n")
	for _, r := range rows {
		env := cell(r.Environment)
		if r.PreviewURL != "" {
			env = fmt.Sprintf("[preview](%s)", r.PreviewURL)
		}
		data := "synthetic"
		if r.Sensitive {
			data = "⚠️ possibly sensitive"
		}
		icon := statusIcon[r.Status]
		if icon == "" {
			icon = cell(r.Status)
		}
		fmt.Fprintf(&b, "| %s | [%s](%s)<br><sub>%s</sub> | %s | %d | %s |\n", icon, cell(r.Title), r.URL, cell(r.Author), env, r.Evidence, data)
	}
	b.WriteString("\n<sub>Evidence opens in Prova (sign-in required). This comment is updated automatically.</sub>\n")
	return b.String()
}

// RenderMissingProof renders the comment for a pull request that changes UI paths and has
// no proof. files are the matching paths; it names up to five.
func RenderMissingProof(files []string, block bool) string {
	var b strings.Builder
	b.WriteString(Marker + "\n### Prova: no proof yet\n\n")
	names := make([]string, 0, 5)
	for i, f := range files {
		if i == 5 {
			break
		}
		names = append(names, "`"+strings.ReplaceAll(cell(f), "`", "")+"`")
	}
	list := strings.Join(names, ", ")
	if len(files) > 5 {
		list += fmt.Sprintf(" and %d more", len(files)-5)
	}
	fmt.Fprintf(&b, "This pull request changes UI paths (%s) but no Prova proof is linked to it. ", list)
	b.WriteString("Any change that affects UI or user-visible behaviour is not ready until a proof is published and linked.\n\n")
	if block {
		b.WriteString("The **Prova proofs** check fails until a proof is linked. ")
	}
	b.WriteString("Ask the coding agent to publish one with the Prova skill. ")
	b.WriteString("UI paths and the check's mode come from `.prova.yml` at the repository root, or Prova's defaults.\n")
	b.WriteString("\n<sub>This comment is updated automatically.</sub>\n")
	return b.String()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// Hash returns a short hash of a comment body, to skip unchanged updates.
func Hash(body string) string {
	h := sha256.Sum256([]byte(body))
	return hex.EncodeToString(h[:8])
}

var (
	sponsorEmail = regexp.MustCompile(`\s*\(for [^()\s]+@[^()\s]+\)`)
	emailAddress = regexp.MustCompile(`[A-Za-z0-9._%+'-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+`)
)

// HideEmails removes e-mail addresses from text Prova posts on GitHub, where comments on
// public repositories are public (ADR 0039): an agent's " (for ana@example.com)" is dropped
// and any other address becomes "someone". Names Prova stores no longer carry addresses;
// this also covers names stored before that.
func HideEmails(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	return emailAddress.ReplaceAllString(sponsorEmail.ReplaceAllString(s, ""), "someone")
}
