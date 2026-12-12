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
	// Verdict is "changes_requested" or "rejected".
	Verdict      string
	Reviewer     string
	OpenComments int
}

// HandoffPrompt is the prompt for the coding agent that answers a proof sent back. It names
// the review note and the comments but never repeats them: comments on public repositories
// are public, while Prova requires sign-in.
func HandoffPrompt(h Handoff) string {
	what := "was sent back in Prova with changes requested."
	if h.Verdict == "rejected" {
		what = "was rejected in Prova: it does not show the change works."
	}
	notes, reply := "", ""
	if h.OpenComments > 0 {
		notes = fmt.Sprintf(" and the %d open review comment%s (list_comments)", h.OpenComments, plural(h.OpenComments))
		reply = ", reply to each comment with what you changed"
	}
	return fmt.Sprintf("Proof %s %s Use Prova to read the review and its note (get_proof)%s, make the changes on this pull request, "+
		"then prove it again with a new proof that supersedes it (create_proof with supersedes %q)%s, and update the Proof section of this pull request's description.",
		h.ProofID, what, notes, h.ProofID, reply)
}

// RenderHandoff renders the hand-off comment: who sent the proof back, a link to it and the
// prompt, so an agent watching the pull request picks the review up.
func RenderHandoff(h Handoff) string {
	var b strings.Builder
	b.WriteString(HandoffMarker + "\n")
	verb, head := "requested changes on", "changes requested"
	if h.Verdict == "rejected" {
		verb, head = "rejected", "proof rejected"
	}
	reviewer := cell(h.Reviewer)
	if reviewer == "" {
		reviewer = "A reviewer"
	}
	fmt.Fprintf(&b, "### Prova: %s\n\n", head)
	fmt.Fprintf(&b, "**%s** %s the proof [%s](%s)", reviewer, verb, strings.NewReplacer("[", "\\[", "]", "\\]").Replace(cell(h.Title)), h.URL)
	if h.OpenComments > 0 {
		fmt.Fprintf(&b, " and left %d open review comment%s", h.OpenComments, plural(h.OpenComments))
	}
	b.WriteString(".\n\n**For the coding agent working on this pull request:**\n\n")
	b.WriteString("> " + HandoffPrompt(h) + "\n\n")
	b.WriteString("<sub>The review note and comments are in Prova (sign-in required). Posted from Prova's hand-off.</sub>\n")
	return b.String()
}
