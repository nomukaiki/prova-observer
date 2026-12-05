package github

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
