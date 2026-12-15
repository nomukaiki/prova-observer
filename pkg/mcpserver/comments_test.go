package mcpserver

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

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

// Agents see that a comment or reply was edited, and when.
func TestViewCommentEdited(t *testing.T) {
	at := timestamppb.New(time.Date(2026, 12, 15, 3, 40, 0, 0, time.UTC))
	c := &provav1.Comment{Id: "c1", Body: "Now blue", EditTime: at, Replies: []*provav1.Comment{{Id: "r1", Body: "Ok"}, {Id: "r2", Body: "Done", EditTime: at}}}
	v := viewComment(c, nil)
	if v.EditedAt != "2026-12-15T03:40:00Z" || v.Replies[0].EditedAt != "" || v.Replies[1].EditedAt != "2026-12-15T03:40:00Z" {
		t.Fatalf("edited: %+v", v)
	}
}

func TestVideoCommentView(t *testing.T) {
	p := &provav1.Proof{Steps: []*provav1.ProofStep{{Action: "Sign in"}}, Evidence: []*provav1.Evidence{{
		Id: "v1", Kind: provav1.EvidenceKind_EVIDENCE_KIND_VIDEO, Title: "Flow", Step: 1, Url: "https://x/blobs/v1",
		Markers: []*provav1.VideoMarker{{StartMs: 0, Title: "Open"}, {StartMs: 3000, Title: "Type"}, {StartMs: 6500, Title: "Click Sign in"}, {StartMs: 9000, Title: "Done"}},
	}}}
	v := viewComment(&provav1.Comment{Id: "c", EvidenceId: "v1", Pin: &provav1.Pin{X: 0.4, Y: 0.6}, TimeRange: &provav1.TimeRange{StartMs: 3200, EndMs: 6600}}, p)
	if v.Image != nil || v.Video == nil {
		t.Fatalf("a video comment should carry video, not image: %+v", v)
	}
	if v.Video.From != "0:03.2" || v.Video.To != "0:06.6" || v.Video.FromSeconds != 3.2 || v.Video.StepAction != "Sign in" {
		t.Fatalf("video view: %+v", v.Video)
	}
	if got := v.Video.Markers; len(got) != 2 || got[0] != "0:03.0 Type" || got[1] != "0:06.5 Click Sign in" {
		t.Fatalf("markers during: %v", got)
	}
	if clock(3723400) != "1:02:03.4" {
		t.Fatal(clock(3723400))
	}
}
