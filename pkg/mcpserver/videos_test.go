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
