package mcpserver

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Videos that agents publish must arrive tagged with their steps and be watchable by a
// person (ADR 0045): add_evidence and start_upload refuse a video without step markers,
// and markers that follow each other too closely come back as warnings about pace.

// minVideoMarkers is how many markers a video needs: the screen it starts on and at least
// one action. A video with a single chapter shows reviewers nothing to jump between.
const minVideoMarkers = 2

// minStepSeconds is the shortest time a step should stay on screen for a person to follow it.
const minStepSeconds = 1.5

// pacing is the recording advice repeated wherever agents read about videos.
const pacing = "Record at a person's pace, not as fast as the browser allows: wait about 1 s before each action, " +
	"type and click visibly (for example Playwright's slowMo of 250-500 ms and typing with a delay), " +
	"and keep each result on screen for 2 s or more before the next step."

// markerRule is the error agents get for an untagged video, saying how to fix it.
const markerRule = "a video needs step markers: send markers with at least %d entries, one for each action it shows " +
	"(at_seconds from the start of the recording, a title such as 'Click Delete account', and the proof step it shows). " +
	"Note the time before each action while recording. " + pacing

// checkVideoMarkers refuses a video without enough titled markers. Other kinds pass.
func checkVideoMarkers(kind provav1.EvidenceKind, in []MarkerIn) error {
	if kind != provav1.EvidenceKind_EVIDENCE_KIND_VIDEO {
		return nil
	}
	if len(in) < minVideoMarkers {
		return fmt.Errorf(markerRule, minVideoMarkers)
	}
	for i, m := range in {
		if strings.TrimSpace(m.Title) == "" {
			return fmt.Errorf("markers[%d].title is empty: name the action that starts there, e.g. 'Click Save'", i)
		}
	}
	return nil
}

// markerWarnings names steps that follow each other too quickly for a person to follow.
func markerWarnings(in []MarkerIn) []string {
	in = slices.Clone(in)
	slices.SortStableFunc(in, func(a, b MarkerIn) int { return cmp.Compare(a.AtSeconds, b.AtSeconds) })
	var w []string
	for i := 1; i < len(in); i++ {
		gap := in[i].AtSeconds - in[i-1].AtSeconds
		if gap < minStepSeconds {
			w = append(w, fmt.Sprintf("Step %q starts %.1f s after %q: too fast for a reviewer to follow. Re-record more slowly. %s",
				in[i].Title, gap, in[i-1].Title, pacing))
		}
	}
	return w
}
