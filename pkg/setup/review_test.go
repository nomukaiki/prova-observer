package setup

import (
	"strings"
	"testing"
)

// TestReviewPrompt: a lane turns the review prompt into a brief for that lane (ADR 0044).
func TestReviewPrompt(t *testing.T) {
	if p := ReviewPrompt("", ""); !strings.Contains(p, "list_review_queue") || strings.Contains(p, "review lane") {
		t.Errorf("default prompt: %s", p)
	}
	if p := ReviewPrompt("proof 123", "Legal"); !strings.Contains(p, "Review proof 123") || !strings.Contains(p, `"Legal" review lane`) || !strings.Contains(p, "get_review_lane") {
		t.Errorf("lane prompt: %s", p)
	}
}
