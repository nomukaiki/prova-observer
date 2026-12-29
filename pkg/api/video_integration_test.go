package api_test

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// TestVideoMarkersAndTimedComments (ADR 0041): agents mark where each step starts in a
// video (ordered by time, checked); reviewers pin comments to a stretch of the video; agents
// read the stretch back; replies and screenshots take no time range.
func TestVideoMarkersAndTimedComments(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	proof := e.createProof(t, "a.test", alice.agent, "acme/video"+e.suffix)
	ev := e.evidence("a.test", alice.agent)
	video := func(markers ...*provav1.VideoMarker) (*connect.Response[provav1.AddEvidenceResponse], error) {
		return ev.AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
			ProofId: proof.GetId(), Step: 1, Kind: provav1.EvidenceKind_EVIDENCE_KIND_VIDEO, Title: "Sign in flow",
			DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC, Content: []byte("\x00\x00\x00\x18ftypmp42"), ContentType: "video/mp4", Markers: markers,
		}))
	}
	res, err := video(&provav1.VideoMarker{StartMs: 4200, Title: "Click Sign in", Step: 1}, &provav1.VideoMarker{StartMs: 0, Title: "Open the page"})
	if err != nil {
		t.Fatal(err)
	}
	v := res.Msg.GetEvidence()
	if m := v.GetMarkers(); len(m) != 2 || m[0].GetTitle() != "Open the page" || m[1].GetStartMs() != 4200 || m[1].GetStep() != 1 {
		t.Fatalf("markers not stored in time order: %v", m)
	}
	for name, bad := range map[string][]*provav1.VideoMarker{
		"no title":      {{StartMs: 10}},
		"negative time": {{StartMs: -1, Title: "x"}},
		"unknown step":  {{StartMs: 0, Title: "x", Step: 2}},
	} {
		if _, err := video(bad...); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	shot := e.addScreenshot(t, alice.agent, proof.GetId(), 0)
	if _, err := ev.SetVideoMarkers(ctx, connect.NewRequest(&provav1.SetVideoMarkersRequest{Id: shot.GetId(), Markers: []*provav1.VideoMarker{{Title: "x"}}})); code(err) != connect.CodeInvalidArgument {
		t.Errorf("markers on a screenshot: %v", err)
	}
	set, err := ev.SetVideoMarkers(ctx, connect.NewRequest(&provav1.SetVideoMarkersRequest{Id: v.GetId(), Markers: []*provav1.VideoMarker{
		{StartMs: 0, Title: "Open the page"}, {StartMs: 3000, Title: "Type the e-mail", Step: 1}, {StartMs: 6500, Title: "Click Sign in", Step: 1},
	}}))
	if err != nil || len(set.Msg.GetEvidence().GetMarkers()) != 3 {
		t.Fatalf("set markers: %v %v", set, err)
	}
	got, err := e.proofs("a.test", alice.agent).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: proof.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range got.Msg.GetProof().GetEvidence() {
		if x.GetId() == v.GetId() && len(x.GetMarkers()) != 3 {
			t.Fatalf("get_proof markers: %v", x.GetMarkers())
		}
	}

	people, agent := e.personComments("a.test", alice), e.agentComments("a.test", alice.agent)
	timed, err := people.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{
		ProofId: proof.GetId(), EvidenceId: v.GetId(), Pin: &provav1.Pin{X: 0.4, Y: 0.6},
		TimeRange: &provav1.TimeRange{StartMs: 3200, EndMs: 6400}, Body: "The e-mail field jumps while typing",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if r := timed.Msg.GetComment().GetTimeRange(); r.GetStartMs() != 3200 || r.GetEndMs() != 6400 {
		t.Fatalf("time range: %v", r)
	}
	for name, bad := range map[string]*provav1.AddCommentRequest{
		"pin on video without time": {ProofId: proof.GetId(), EvidenceId: v.GetId(), Pin: &provav1.Pin{X: 0.5, Y: 0.5}, Body: "x"},
		"end before start":          {ProofId: proof.GetId(), EvidenceId: v.GetId(), TimeRange: &provav1.TimeRange{StartMs: 5, EndMs: 4}, Body: "x"},
		"time on a screenshot":      {ProofId: proof.GetId(), EvidenceId: shot.GetId(), TimeRange: &provav1.TimeRange{StartMs: 0, EndMs: 1}, Body: "x"},
		"time without evidence":     {ProofId: proof.GetId(), TimeRange: &provav1.TimeRange{StartMs: 0, EndMs: 1}, Body: "x"},
		"time on a reply":           {ParentId: timed.Msg.GetComment().GetId(), TimeRange: &provav1.TimeRange{StartMs: 0, EndMs: 1}, Body: "x"},
	} {
		if _, err := people.AddComment(ctx, connect.NewRequest(bad)); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A comment on the whole video needs no time range.
	if _, err := people.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: proof.GetId(), EvidenceId: v.GetId(), Body: "Record it slower"})); err != nil {
		t.Fatal(err)
	}
	list, err := agent.ListComments(ctx, connect.NewRequest(&provav1.ListCommentsRequest{ProofId: proof.GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	c := list.Msg.GetComments()
	if len(c) != 2 || c[0].GetTimeRange().GetEndMs() != 6400 || c[0].GetPin().GetX() != 0.4 || c[1].GetTimeRange() != nil || c[1].GetEvidenceId() != v.GetId() {
		t.Fatalf("agent's view: %v", c)
	}
}

// TestVideoCaptions (ADR 0061): a video's subtitles are stored in time order and checked, can
// be replaced, and a failed proof whose video does not say what went wrong is warned about.
func TestVideoCaptions(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	alice := e.join(t, e.orgA, store.RoleMember)
	proof := e.createProof(t, "a.test", alice.agent, "acme/captions"+e.suffix)
	ev := e.evidence("a.test", alice.agent)
	goal, expect, problem := provav1.CaptionKind_CAPTION_KIND_GOAL, provav1.CaptionKind_CAPTION_KIND_EXPECT, provav1.CaptionKind_CAPTION_KIND_PROBLEM
	add := func(kind provav1.EvidenceKind, ct string, captions ...*provav1.VideoCaption) (*connect.Response[provav1.AddEvidenceResponse], error) {
		return ev.AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
			ProofId: proof.GetId(), Step: 1, Kind: kind, Title: "Sign in flow", DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC,
			Content: []byte("\x00\x00\x00\x18ftypmp42"), ContentType: ct, Captions: captions,
		}))
	}
	video := provav1.EvidenceKind_EVIDENCE_KIND_VIDEO
	res, err := add(video, "video/mp4", &provav1.VideoCaption{StartMs: 4000, Kind: expect, Text: "The home\npage opens."}, &provav1.VideoCaption{Kind: goal, Text: "Sign in with a code."})
	if err != nil {
		t.Fatal(err)
	}
	v := res.Msg.GetEvidence()
	if c := v.GetCaptions(); len(c) != 2 || c[0].GetKind() != goal || c[1].GetStartMs() != 4000 || c[1].GetText() != "The home page opens." {
		t.Fatalf("captions not stored in time order on one line: %v", c)
	}
	for name, bad := range map[string][]*provav1.VideoCaption{
		"no text":       {{Kind: goal}},
		"too long":      {{Kind: goal, Text: strings.Repeat("a", 201)}},
		"negative time": {{StartMs: -1, Text: "x"}},
		"unknown kind":  {{Kind: 99, Text: "x"}},
		"same start":    {{Text: "x"}, {Text: "y"}},
	} {
		if _, err := add(video, "video/mp4", bad...); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := add(provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, "image/png", &provav1.VideoCaption{Text: "x"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("captions on a screenshot: %v", err)
	}
	failed := func() string {
		t.Helper()
		st, err := e.proofs("a.test", alice.agent).SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: proof.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_FAILED}))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(st.Msg.GetWarnings(), "\n")
	}
	if w := failed(); !strings.Contains(w, "do not say what went wrong") {
		t.Errorf("no warning about an unexplained failure: %s", w)
	}
	set, err := ev.SetVideoCaptions(ctx, connect.NewRequest(&provav1.SetVideoCaptionsRequest{Id: v.GetId(), Captions: []*provav1.VideoCaption{
		{Kind: goal, Text: "Sign in with a code."}, {StartMs: 3000, Kind: problem, Text: "The code was refused."},
	}}))
	if err != nil || len(set.Msg.GetEvidence().GetCaptions()) != 2 || set.Msg.GetEvidence().GetCaptions()[1].GetKind() != problem {
		t.Fatalf("set captions: %v %v", set, err)
	}
	if w := failed(); strings.Contains(w, "do not say what went wrong") {
		t.Errorf("warned although the video explains the failure: %s", w)
	}
}
