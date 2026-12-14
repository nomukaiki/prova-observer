package github

import (
	"fmt"
	"strings"
)

// HandoffMarker starts every hand-off comment (ADR 0031).
const HandoffMarker = "<!-- prova:handoff -->"

// Handoff is what a hand-off comment says about a proof sent back.
type Handoff struct {
	ProofID string
	Title   string
	URL     string
	// Verdict is "approved", "changes_requested" or "rejected".
	Verdict      string
	Reviewer     string
	OpenComments int
}

// RenderHandoff renders the hand-off comment: who reviewed the proof and how, a link to it,
// and one line for the coding agent: for a proof sent back, read the review with Prova's
// get_proof, which says what to do next; for an approval, that there is nothing to change.
// It never repeats the review note or the comments: comments on public repositories are
// public, while Prova requires sign-in.
func RenderHandoff(h Handoff) string {
	var b strings.Builder
	b.WriteString(HandoffMarker + "\n")
	verb, head := "requested changes on", "changes requested"
	switch h.Verdict {
	case "rejected":
		verb, head = "rejected", "proof rejected"
	case "approved":
		verb, head = "approved", "proof approved"
	}
	reviewer := cell(h.Reviewer)
	if reviewer == "" {
		reviewer = "A reviewer"
	}
	fmt.Fprintf(&b, "### Prova: %s\n\n", head)
	title := strings.NewReplacer("[", "\\[", "]", "\\]").Replace(cell(h.Title))
	fmt.Fprintf(&b, "**%s** %s the proof [%s](%s)", reviewer, verb, title, h.URL)
	if h.OpenComments > 0 {
		fmt.Fprintf(&b, " and left %d open review comment%s", h.OpenComments, plural(h.OpenComments))
	}
	if h.Verdict == "approved" && h.OpenComments == 0 {
		b.WriteString(".\n\nCoding agent: the proof is approved; nothing to change for it.\n")
		return b.String()
	}
	fmt.Fprintf(&b, ".\n\nCoding agent: read the review with Prova's `get_proof` for proof `%s`; it says what to do next.\n", h.ProofID)
	return b.String()
}
