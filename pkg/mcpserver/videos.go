package mcpserver

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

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

// Videos also arrive explained (ADR 0061): subtitles that say what the agent wants to achieve,
// what it is about to do, what to expect and what went wrong.

// readingSpeed is how many characters a second people read comfortably in subtitles.
const readingSpeed = 17

// captionKinds are the kinds agents send; every caption needs one.
var captionKinds = map[string]provav1.CaptionKind{
	"goal":    provav1.CaptionKind_CAPTION_KIND_GOAL,
	"action":  provav1.CaptionKind_CAPTION_KIND_ACTION,
	"expect":  provav1.CaptionKind_CAPTION_KIND_EXPECT,
	"problem": provav1.CaptionKind_CAPTION_KIND_PROBLEM,
}

// captionRule is the error agents get for a video that does not explain itself.
const captionRule = "a video needs captions, the subtitles that explain it to the reviewer; this one has no %s. " +
	"Send captions with at_seconds, kind and text: first the goal (what you are trying to achieve), then before each action " +
	"what you are about to do (action) and what should happen (expect), and, where something is not as expected, " +
	"what went wrong and why (problem). You can add them to a finished recording, as long as each stays up long enough to read."

func checkVideo(kind provav1.EvidenceKind, markers []MarkerIn, captions []CaptionIn) error {
	if err := checkVideoMarkers(kind, markers); err != nil {
		return err
	}
	return checkVideoCaptions(kind, captions)
}

// checkVideoCaptions refuses a video whose captions do not open with the goal, or never say
// what happens next or what to expect. Other kinds pass.
func checkVideoCaptions(kind provav1.EvidenceKind, in []CaptionIn) error {
	if kind != provav1.EvidenceKind_EVIDENCE_KIND_VIDEO {
		return nil
	}
	for _, want := range []string{"goal", "action", "expect"} {
		if !slices.ContainsFunc(in, func(c CaptionIn) bool { return strings.EqualFold(c.Kind, want) }) {
			return fmt.Errorf(captionRule, want)
		}
	}
	first := slices.MinFunc(in, func(a, b CaptionIn) int { return cmp.Compare(a.AtSeconds, b.AtSeconds) })
	if !strings.EqualFold(first.Kind, "goal") {
		return fmt.Errorf("the first caption must be the goal, so the reviewer knows what you are trying to achieve before anything happens; yours is %q", first.Kind)
	}
	return nil
}

// captionWarnings names captions replaced before a person can read them. The last one has no
// next caption, and the video's length is not known here, so it is not checked.
func captionWarnings(in []CaptionIn) []string {
	in = slices.Clone(in)
	slices.SortStableFunc(in, func(a, b CaptionIn) int { return cmp.Compare(a.AtSeconds, b.AtSeconds) })
	var w []string
	for i := 0; i+1 < len(in); i++ {
		shown := in[i+1].AtSeconds - in[i].AtSeconds
		need := max(minStepSeconds, float64(utf8.RuneCountInString(in[i].Text))/readingSpeed)
		if shown < need {
			w = append(w, fmt.Sprintf("Caption %q shows for %.1f s and takes about %.1f s to read. Shorten it, or re-record with a longer pause there.", in[i].Text, shown, need))
		}
	}
	return w
}
