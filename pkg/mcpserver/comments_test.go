package mcpserver

import (
	"testing"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

func TestPinWords(t *testing.T) {
	for _, c := range []struct {
		x, y float64
		want string
	}{
		{0.18, 0.32, "18% from the left, 32% from the top (top left of the image)"},
		{0.5, 0.5, "50% from the left, 50% from the top (center of the image)"},
		{0.9, 0.95, "90% from the left, 95% from the top (bottom right of the image)"},
	} {
		if got := pinWords(c.x, c.y); got != c.want {
			t.Errorf("pinWords(%v, %v) = %q, want %q", c.x, c.y, got, c.want)
		}
	}
}

// A pinned thread names its screenshot, the step it shows and where the pin is.
func TestViewComment(t *testing.T) {
	p := &provav1.Proof{Steps: []*provav1.ProofStep{{Action: "Open settings"}}, Evidence: []*provav1.Evidence{{Id: "e1", Title: "Settings", Step: 1, Url: "https://x/blobs/e1"}}}
	c := &provav1.Comment{Id: "c1", Number: 2, Body: "Too tight", EvidenceId: "e1", Pin: &provav1.Pin{X: 0.123456, Y: 0.5},
		Replies: []*provav1.Comment{{Id: "r1", Body: "Fixed", Author: &provav1.Author{DisplayName: "Claude"}}}}
	v := viewComment(c, p)
	if v.Image == nil || v.Image.Title != "Settings" || v.Image.StepAction != "Open settings" || v.Image.URL == "" {
		t.Fatalf("image: %+v", v.Image)
	}
	if v.Pin == nil || v.Pin.X != 0.1235 || v.Number != 2 || len(v.Replies) != 1 || v.Replies[0].Author != "Claude" {
		t.Fatalf("view: %+v", v)
	}
}
