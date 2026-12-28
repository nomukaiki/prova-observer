package mcpserver

import (
	"strings"
	"testing"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

func TestCheckVideoMarkers(t *testing.T) {
	video := provav1.EvidenceKind_EVIDENCE_KIND_VIDEO
	two := []MarkerIn{{AtSeconds: 0, Title: "Settings open"}, {AtSeconds: 3, Title: "Click Delete account"}}
	for _, tc := range []struct {
		name    string
		kind    provav1.EvidenceKind
		markers []MarkerIn
		want    string
	}{
		{"screenshot needs none", provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, nil, ""},
		{"video without markers", video, nil, "needs step markers"},
		{"video with one marker", video, two[:1], "at least 2"},
		{"untitled marker", video, []MarkerIn{two[0], {AtSeconds: 3}}, "markers[1].title is empty"},
		{"tagged video", video, two, ""},
	} {
		err := checkVideoMarkers(tc.kind, tc.markers)
		if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestCheckVideoCaptions(t *testing.T) {
	video := provav1.EvidenceKind_EVIDENCE_KIND_VIDEO
	goal, action, expect := CaptionIn{AtSeconds: 0, Kind: "goal"}, CaptionIn{AtSeconds: 3, Kind: "action"}, CaptionIn{AtSeconds: 6, Kind: "Expect"}
	for _, tc := range []struct {
		name     string
		kind     provav1.EvidenceKind
		captions []CaptionIn
		want     string
	}{
		{"screenshot needs none", provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, nil, ""},
		{"video without captions", video, nil, "has no goal"},
		{"never says what to expect", video, []CaptionIn{goal, action}, "has no expect"},
		{"goal comes later", video, []CaptionIn{{AtSeconds: 9, Kind: "goal"}, action, expect}, "first caption must be the goal"},
		{"explained, sent out of order", video, []CaptionIn{expect, action, goal}, ""},
	} {
		err := checkVideoCaptions(tc.kind, tc.captions)
		if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	if _, err := toCaptions([]CaptionIn{{Kind: "hint", Text: "x"}}); err == nil {
		t.Error("an unknown kind was accepted")
	}
}

func TestCaptionWarnings(t *testing.T) {
	long := strings.Repeat("é", 85) // 5 s to read, counted in characters rather than bytes
	if w := captionWarnings([]CaptionIn{{AtSeconds: 0, Text: long}, {AtSeconds: 5.1, Text: "Saved"}}); len(w) != 0 {
		t.Errorf("readable captions warned: %v", w)
	}
	w := captionWarnings([]CaptionIn{{AtSeconds: 3, Text: "Saved"}, {AtSeconds: 0, Text: long}})
	if len(w) != 1 || !strings.Contains(w[0], "shows for 3.0 s and takes about 5.0 s to read") {
		t.Errorf("warnings = %v, want one for the long caption", w)
	}
}

func TestMarkerWarnings(t *testing.T) {
	slow := []MarkerIn{{AtSeconds: 0, Title: "a"}, {AtSeconds: 2.5, Title: "b"}, {AtSeconds: 5, Title: "c"}}
	if w := markerWarnings(slow); len(w) != 0 {
		t.Errorf("person-paced video warned: %v", w)
	}
	// Out of order on purpose: steps are compared in time order.
	fast := []MarkerIn{{AtSeconds: 1.2, Title: "Click Delete"}, {AtSeconds: 0, Title: "Agree"}, {AtSeconds: 4, Title: "Done"}}
	w := markerWarnings(fast)
	if len(w) != 1 || !strings.Contains(w[0], `"Click Delete" starts 1.2 s after "Agree"`) || !strings.Contains(w[0], "person's pace") {
		t.Errorf("warnings = %v, want one pace warning for Click Delete", w)
	}
}
