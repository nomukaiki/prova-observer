package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ApprovalMarker starts the body of every approving review Prova submits (ADR 0037).
const ApprovalMarker = "<!-- prova:approval -->"

// Approval is what an approving review says about the proof it follows.
type Approval struct {
	Title    string
	URL      string
	Reviewer string
	// Commit is the commit the proof ran on; empty when the proof did not say.
	Commit string
}

// RenderApproval renders the body of the approving review: who approved which proof, and
// the commit it ran on. It never repeats the review note: reviews on public repositories
// are public, while Prova requires sign-in.
func RenderApproval(a Approval) string {
	var b strings.Builder
	b.WriteString(ApprovalMarker + "\n")
	reviewer := cell(a.Reviewer)
	if reviewer == "" {
		reviewer = "A reviewer"
	}
	title := strings.NewReplacer("[", "\\[", "]", "\\]").Replace(cell(a.Title))
	fmt.Fprintf(&b, "### Prova: proof approved\n\n**%s** approved the proof [%s](%s)", reviewer, title, a.URL)
	if c := cell(a.Commit); c != "" {
		if len(c) > 7 {
			c = c[:7]
		}
		fmt.Fprintf(&b, " for commit `%s`", c)
	}
	b.WriteString(", so Prova approves this pull request.\n")
	return b.String()
}

// ErrOwnPullRequest is returned when GitHub refuses an approval because the App opened the
// pull request itself.
var ErrOwnPullRequest = errors.New("github: the GitHub App cannot approve a pull request it opened")

// ApprovePullRequest submits an approving review on a pull request and returns its id and
// web link.
func (a *App) ApprovePullRequest(ctx context.Context, installationID int64, repo string, number int, body string) (int64, string, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return 0, "", err
	}
	var out struct {
		ID      int64  `json:"id"`
		HTMLURL string `json:"html_url"`
	}
	err = a.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/pulls/%d/reviews", repo, number), tok, map[string]string{"event": "APPROVE", "body": body}, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(ae.Body), "your own pull request") {
		return 0, "", ErrOwnPullRequest
	}
	return out.ID, out.HTMLURL, err
}

// DismissReview dismisses a review Prova submitted. A review or pull request that no longer
// exists counts as dismissed.
func (a *App) DismissReview(ctx context.Context, installationID int64, repo string, number int, reviewID int64, message string) error {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return err
	}
	err = a.do(ctx, http.MethodPut, fmt.Sprintf("/repos/%s/pulls/%d/reviews/%d/dismissals", repo, number, reviewID), tok,
		map[string]string{"message": message, "event": "DISMISS"}, nil)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil
	}
	return err
}
