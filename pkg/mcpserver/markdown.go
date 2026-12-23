package mcpserver

import (
	"fmt"
	"strings"

	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/setup"
)

// The Proof section agents paste into a pull request description (ADR 0016). It does not
// depend on the GitHub App, so it shows on every repository. Screenshots are embedded
// through embed URLs; GitHub does not play videos from other sites, so videos are links.
// Evidence without an embed URL (not synthetic, HTTP exchanges, logs) stays in Prova.

// SectionHeading starts the section, so agents can find and replace it on later updates.
const SectionHeading = setup.ProofSectionHeading

// sectionHowTo tells the agent what to do with the section.
const sectionHowTo = "Put pull_request_section in the pull request description, replacing any earlier \"" + SectionHeading + "\" section, and keep it current when proofs change. Do this on every repository: Prova's pull request comment only appears where its GitHub App is installed."

var statusIcons = map[string]string{"passed": "✅", "failed": "❌", "blocked": "⛔", "draft": "📝"}

// mdText makes s safe inside link text or image alt text on one line. The section goes in
// pull request descriptions, so it carries no e-mail addresses (ADR 0039).
func mdText(s string) string {
	s = strings.Join(strings.Fields(github.HideEmails(s)), " ")
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, `<`, `&lt;`, `>`, `&gt;`).Replace(s)
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

// renderSection returns the Markdown Proof section for proofs, or "" when there are none.
func renderSection(proofs []proofView) string {
	if len(proofs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(SectionHeading + "\n")
	for _, p := range proofs {
		b.WriteString("\n")
		renderProof(&b, p)
	}
	return b.String()
}

func renderProof(b *strings.Builder, p proofView) {
	icon := statusIcons[p.Status]
	if icon == "" {
		icon = "📝"
	}
	fmt.Fprintf(b, "### %s [%s](%s)\n\n", icon, mdText(p.Title), p.URL)
	var meta []string
	if p.Status != "" {
		meta = append(meta, "**"+p.Status+"**")
	}
	if p.Environment != "" {
		env := map[string]string{"local": "locally", "ci": "in CI", "preview": "in preview"}[p.Environment]
		if env == "" {
			env = "in " + p.Environment
		}
		if p.EnvironmentURL != "" {
			env = "[" + env + "](" + p.EnvironmentURL + ")"
		}
		meta = append(meta, "ran "+env)
	}
	if p.CommitSHA != "" {
		sha := p.CommitSHA
		if len(sha) > 7 {
			sha = sha[:7]
		}
		meta = append(meta, "commit `"+sha+"`")
	}
	if p.Version != "" {
		meta = append(meta, mdText(p.Version))
	}
	if p.Sensitivity == "possibly_sensitive" {
		meta = append(meta, "possibly sensitive data")
	}
	if r := p.Review; r != nil && r.Verdict != "" {
		by := ""
		if r.Reviewer != "" {
			by = " by " + mdText(r.Reviewer)
		}
		meta = append(meta, strings.ReplaceAll(r.Verdict, "_", " ")+by)
	}
	if len(p.SupersededBy) > 0 {
		last := p.SupersededBy[len(p.SupersededBy)-1]
		meta = append(meta, "replaced by ["+mdText(last.Title)+"]("+last.URL+")")
	}
	if len(meta) > 0 {
		b.WriteString(strings.Join(meta, " · ") + "\n\n")
	}
	if r := strings.TrimSpace(p.ActualResult); r != "" {
		b.WriteString(r + "\n\n")
	}

	// Evidence in step order, captioned with the step's action.
	actions := map[int]string{}
	for _, s := range p.Steps {
		actions[s.Number] = s.Action
	}
	kept := 0
	for _, e := range p.Evidence {
		if e.EmbedURL == "" {
			kept++
			continue
		}
		caption := e.Title
		if e.Step > 0 {
			step := fmt.Sprintf("Step %d", e.Step)
			if a := actions[e.Step]; a != "" {
				step += ": " + a
			}
			if caption == "" {
				caption = step
			} else {
				caption = step + " · " + caption
			}
		}
		switch e.Kind {
		case "video":
			label := "Video"
			if caption != "" {
				label += ": " + caption
			}
			size := ""
			if e.SizeBytes > 0 {
				size = " (" + humanSize(e.SizeBytes) + ")"
			}
			fmt.Fprintf(b, "▶️ [%s](%s)%s\n\n", mdText(label), e.EmbedURL, size)
		default:
			if caption != "" {
				b.WriteString("**" + mdText(caption) + "**\n\n")
			}
			alt := caption
			if alt == "" {
				alt = "Screenshot"
			}
			fmt.Fprintf(b, "![%s](%s)\n\n", mdText(alt), e.EmbedURL)
		}
	}
	switch {
	case kept == 1:
		fmt.Fprintf(b, "_1 more evidence item is in [Prova](%s)._\n", p.URL)
	case kept > 1:
		fmt.Fprintf(b, "_%d more evidence items are in [Prova](%s)._\n", kept, p.URL)
	}
}
