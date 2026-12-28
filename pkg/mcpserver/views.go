package mcpserver

import (
	"fmt"
	"strings"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Views are the tool outputs: flat JSON with lower-case enum values, so agents read them
// easily and their output schemas stay small.

type stepView struct {
	Number   int    `json:"number"`
	Action   string `json:"action"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
	Status   string `json:"status,omitempty"`
}

type linkView struct {
	Repository        string `json:"repository"`
	PullRequestNumber int    `json:"pull_request_number,omitempty"`
	PullRequestTitle  string `json:"pull_request_title,omitempty"`
	PullRequestURL    string `json:"pull_request_url,omitempty"`
	PullRequestState  string `json:"pull_request_state,omitempty"`
	CommitSHA         string `json:"commit_sha,omitempty"`
}

type evidenceView struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Step        int    `json:"step,omitempty"`
	Title       string `json:"title,omitempty"`
	DataSource  string `json:"data_source"`
	State       string `json:"state"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	// URL downloads the evidence for 15 minutes.
	URL string `json:"url,omitempty"`
	// EmbedURL is a long-lived link for pull request descriptions (synthetic screenshots
	// and videos only).
	EmbedURL string `json:"embed_url,omitempty"`
	// Markers are where each step starts in a video.
	Markers []markerView `json:"markers,omitempty"`
	// Captions are a video's subtitles: the agent explaining what it shows.
	Captions []captionView `json:"captions,omitempty"`
}

type captionView struct {
	At        string  `json:"at"`
	AtSeconds float64 `json:"at_seconds"`
	Kind      string  `json:"kind,omitempty"`
	Text      string  `json:"text"`
}

type markerView struct {
	At        string  `json:"at"`
	AtSeconds float64 `json:"at_seconds"`
	Title     string  `json:"title"`
	Step      int     `json:"step,omitempty"`
}

type proofView struct {
	ID               string         `json:"id"`
	Title            string         `json:"title"`
	Status           string         `json:"status"`
	Sensitivity      string         `json:"sensitivity"`
	URL              string         `json:"url"`
	Summary          string         `json:"summary,omitempty"`
	Preconditions    string         `json:"preconditions,omitempty"`
	ExpectedResult   string         `json:"expected_result,omitempty"`
	ActualResult     string         `json:"actual_result,omitempty"`
	Environment      string         `json:"environment,omitempty"`
	EnvironmentURL   string         `json:"environment_url,omitempty"`
	EnvironmentLabel string         `json:"environment_label,omitempty"`
	CommitSHA        string         `json:"commit_sha,omitempty"`
	Version          string         `json:"version,omitempty"`
	App              string         `json:"app,omitempty"`
	Author           string         `json:"author,omitempty"`
	Steps            []stepView     `json:"steps,omitempty"`
	Links            []linkView     `json:"links,omitempty"`
	Evidence         []evidenceView `json:"evidence,omitempty"`
	EvidenceCount    int            `json:"evidence_count"`
	OpenComments     int            `json:"open_comments,omitempty"`
	// OpenBlockers counts open review items marked blocker (ADR 0043).
	OpenBlockers int `json:"open_blockers,omitempty"`
	// Round is which round of review this is: 1, or one more than the proof it supersedes.
	Round     int    `json:"round,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// Review is a reviewer's verdict (a person's or a reviewer agent's); a reviewed proof
	// no longer changes.
	Review       *reviewView `json:"review,omitempty"`
	Supersedes   *refView    `json:"supersedes,omitempty"`
	SupersededBy []refView   `json:"superseded_by,omitempty"`
	// WaitingFor names the people whose review the proof still needs, one entry for
	// each review (ADR 0056).
	WaitingFor []string `json:"waiting_for,omitempty"`
	// Reviewers are the people asked to review it, and everyone who reviewed the whole proof.
	Reviewers []reviewerView `json:"reviewers,omitempty"`
	// Lanes is where the proof stands in each review lane of its app (ADR 0044).
	Lanes []laneStateView `json:"lanes,omitempty"`
	// Closed is set when a person closed the proof (separate from review).
	Closed *closedView `json:"closed,omitempty"`
	// Regression is what happened to the application's approved scenarios (ADR 0058).
	Regression *regressionView `json:"regression,omitempty"`
	// RegressionCheck is active when later changes are checked against this proof, or
	// excluded when a person took it out.
	RegressionCheck string `json:"regression_check,omitempty"`
	// NextStep says what to do with a proof a person sent back that no proof replaces yet.
	NextStep string `json:"next_step,omitempty"`
}

type reviewerView struct {
	Name string `json:"name"`
	// Source is asked (by name, for this proof), application (a reviewer or owner of the
	// application) or empty (reviewed without being asked).
	Source  string      `json:"source,omitempty"`
	AskedBy string      `json:"asked_by,omitempty"`
	Waiting bool        `json:"waiting"`
	Review  *reviewView `json:"review,omitempty"`
}

type laneStateView struct {
	LaneID   string `json:"lane_id"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	// State is waiting, awaiting_sign_off (an agent's verdict waits for a person), approved,
	// changes_requested or rejected.
	State        string      `json:"state"`
	AgentReview  *reviewView `json:"agent_review,omitempty"`
	PersonReview *reviewView `json:"person_review,omitempty"`
	OpenBlockers int         `json:"open_blockers,omitempty"`
}

func viewReview(r *provav1.ProofReview) *reviewView {
	if r == nil {
		return nil
	}
	v := &reviewView{Verdict: enumName(r.GetVerdict().String(), "REVIEW_VERDICT_"), Reviewer: r.GetReviewer().GetDisplayName(), Note: r.GetNote(),
		ReviewerKind: enumName(r.GetReviewer().GetKind().String(), "AUTHOR_KIND_")}
	if t := r.GetReviewTime(); t != nil {
		v.ReviewedAt = t.AsTime().UTC().Format("2006-01-02T15:04:05Z")
	}
	return v
}

type closedView struct {
	By string `json:"by,omitempty"`
	At string `json:"at,omitempty"`
}

type reviewView struct {
	Verdict  string `json:"verdict"`
	Reviewer string `json:"reviewer,omitempty"`
	// ReviewerKind is "user" (a person) or "agent" (a reviewer MCP client).
	ReviewerKind string `json:"reviewer_kind,omitempty"`
	ReviewedAt   string `json:"reviewed_at,omitempty"`
	Note         string `json:"note,omitempty"`
}

type refView struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status,omitempty"`
	Review  string `json:"review,omitempty"`
	URL     string `json:"url"`
	Deleted bool   `json:"deleted,omitempty"`
}

func viewRef(r *provav1.ProofRef) refView {
	return refView{ID: r.GetId(), Title: r.GetTitle(), Status: enumName(r.GetStatus().String(), "PROOF_STATUS_"),
		Review: enumName(r.GetReview().String(), "REVIEW_VERDICT_"), URL: r.GetUrl(), Deleted: r.GetFolder() == provav1.ProofFolder_PROOF_FOLDER_DELETED}
}

func enumName(s, prefix string) string {
	s = strings.TrimPrefix(s, prefix)
	if s == "UNSPECIFIED" {
		return ""
	}
	return strings.ToLower(s)
}

func viewEvidence(e *provav1.Evidence) evidenceView {
	ds := enumName(e.GetDataSource().String(), "DATA_SOURCE_")
	if ds == "" {
		ds = "unknown"
	}
	v := evidenceView{
		ID: e.GetId(), Kind: enumName(e.GetKind().String(), "EVIDENCE_KIND_"), Step: int(e.GetStep()), Title: e.GetTitle(),
		DataSource: ds, State: enumName(e.GetState().String(), "EVIDENCE_STATE_"), ContentType: e.GetContentType(),
		SizeBytes: e.GetSizeBytes(), URL: e.GetUrl(), EmbedURL: e.GetEmbedUrl(),
	}
	for _, m := range e.GetMarkers() {
		v.Markers = append(v.Markers, markerView{At: clock(m.GetStartMs()), AtSeconds: seconds(m.GetStartMs()), Title: m.GetTitle(), Step: int(m.GetStep())})
	}
	for _, c := range e.GetCaptions() {
		v.Captions = append(v.Captions, captionView{At: clock(c.GetStartMs()), AtSeconds: seconds(c.GetStartMs()), Kind: enumName(c.GetKind().String(), "CAPTION_KIND_"), Text: c.GetText()})
	}
	return v
}

// clock writes a video time as m:ss.s (h:mm:ss.s past an hour), as players show it.
func clock(ms int64) string {
	t := (ms + 50) / 100 // tenths
	h, m, sec, d := t/36000, t/600%60, t/10%60, t%10
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d.%d", h, m, sec, d)
	}
	return fmt.Sprintf("%d:%02d.%d", m, sec, d)
}

func seconds(ms int64) float64 { return float64(ms) / 1000 }

func viewProof(p *provav1.Proof) proofView {
	v := proofView{
		ID: p.GetId(), Title: p.GetTitle(), Status: enumName(p.GetStatus().String(), "PROOF_STATUS_"),
		Sensitivity: enumName(p.GetSensitivity().String(), "SENSITIVITY_"), URL: p.GetUrl(), Summary: p.GetSummary(),
		Preconditions: p.GetPreconditions(), ExpectedResult: p.GetExpectedResult(), ActualResult: p.GetActualResult(),
		Environment: enumName(p.GetEnvironment().GetKind().String(), "ENVIRONMENT_KIND_"), EnvironmentURL: p.GetEnvironment().GetUrl(),
		EnvironmentLabel: p.GetEnvironment().GetLabel(), CommitSHA: p.GetCommitSha(), Version: p.GetVersion(), App: p.GetApp(), Author: p.GetAuthor().GetDisplayName(),
		EvidenceCount: int(p.GetEvidenceCount()), OpenComments: int(p.GetOpenCommentCount()),
		OpenBlockers: int(p.GetOpenBlockerCount()), Round: int(p.GetRound()),
	}
	if t := p.GetUpdateTime(); t != nil {
		v.UpdatedAt = t.AsTime().UTC().Format("2006-01-02T15:04:05Z")
	}
	for i, st := range p.GetSteps() {
		v.Steps = append(v.Steps, stepView{Number: i + 1, Action: st.GetAction(), Expected: st.GetExpected(), Actual: st.GetActual(), Status: enumName(st.GetStatus().String(), "PROOF_STATUS_")})
	}
	for _, l := range p.GetLinks() {
		v.Links = append(v.Links, linkView{Repository: l.GetRepository(), PullRequestNumber: int(l.GetPullRequestNumber()), PullRequestTitle: l.GetPullRequestTitle(), PullRequestURL: l.GetPullRequestUrl(), PullRequestState: l.GetPullRequestState(), CommitSHA: l.GetCommitSha()})
	}
	for _, e := range p.GetEvidence() {
		v.Evidence = append(v.Evidence, viewEvidence(e))
	}
	v.Review = viewReview(p.GetReview())
	if r := p.GetSupersedes(); r != nil {
		x := viewRef(r)
		v.Supersedes = &x
	}
	for _, r := range p.GetSupersededBy() {
		v.SupersededBy = append(v.SupersededBy, viewRef(r))
	}
	if t := p.GetCloseTime(); t != nil {
		v.Closed = &closedView{By: p.GetClosedBy().GetDisplayName(), At: t.AsTime().UTC().Format("2006-01-02T15:04:05Z")}
	}
	for _, r := range p.GetReviewers() {
		v.Reviewers = append(v.Reviewers, reviewerView{Name: r.GetReviewer().GetDisplayName(), Source: r.GetSource(), AskedBy: r.GetAskedBy().GetDisplayName(),
			Waiting: r.GetWaiting(), Review: viewReview(r.GetReview())})
	}
	v.WaitingFor = waitingFor(p)
	for _, l := range p.GetLanes() {
		v.Lanes = append(v.Lanes, laneStateView{LaneID: l.GetLaneId(), Name: l.GetName(), Required: l.GetRequired(), State: l.GetState(),
			AgentReview: viewReview(l.GetAgentReview()), PersonReview: viewReview(l.GetPersonReview()), OpenBlockers: int(l.GetOpenBlockerCount())})
	}
	v.Regression = viewRegression(p.GetRegression())
	v.RegressionCheck = enumName(p.GetRegressionCheck().String(), "REGRESSION_CHECK_STATE_")
	v.NextStep = sentBackNextStep(p)
	return v
}

var reviewFilters = map[string]provav1.ReviewFilter{
	"none": provav1.ReviewFilter_REVIEW_FILTER_NOT_REVIEWED, "approved": provav1.ReviewFilter_REVIEW_FILTER_APPROVED,
	"rejected": provav1.ReviewFilter_REVIEW_FILTER_REJECTED, "changes_requested": provav1.ReviewFilter_REVIEW_FILTER_CHANGES_REQUESTED,
}

var statuses = map[string]provav1.ProofStatus{
	"draft": provav1.ProofStatus_PROOF_STATUS_DRAFT, "passed": provav1.ProofStatus_PROOF_STATUS_PASSED,
	"failed": provav1.ProofStatus_PROOF_STATUS_FAILED, "blocked": provav1.ProofStatus_PROOF_STATUS_BLOCKED,
}

var envKinds = map[string]provav1.EnvironmentKind{
	"local": provav1.EnvironmentKind_ENVIRONMENT_KIND_LOCAL, "preview": provav1.EnvironmentKind_ENVIRONMENT_KIND_PREVIEW,
	"ci": provav1.EnvironmentKind_ENVIRONMENT_KIND_CI,
}

var evidenceKinds = map[string]provav1.EvidenceKind{
	"screenshot": provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, "video": provav1.EvidenceKind_EVIDENCE_KIND_VIDEO,
	"http_exchange": provav1.EvidenceKind_EVIDENCE_KIND_HTTP_EXCHANGE, "log": provav1.EvidenceKind_EVIDENCE_KIND_LOG,
	"note": provav1.EvidenceKind_EVIDENCE_KIND_NOTE, "file": provav1.EvidenceKind_EVIDENCE_KIND_FILE,
}

var dataSources = map[string]provav1.DataSource{
	"synthetic": provav1.DataSource_DATA_SOURCE_SYNTHETIC, "production": provav1.DataSource_DATA_SOURCE_PRODUCTION,
	"unknown": provav1.DataSource_DATA_SOURCE_UNSPECIFIED,
}

// sentBackNextStep tells the agent how to answer a proof a reviewer sent back (changes
// requested or rejected), so a short hand-off ("read the review with get_proof") is enough.
// Empty for other proofs and for proofs a newer proof already replaces.
func sentBackNextStep(p *provav1.Proof) string {
	v := p.GetReview().GetVerdict()
	if (v != provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED && v != provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED) || len(p.GetSupersededBy()) > 0 {
		return ""
	}
	why := "changes were requested: change the code as review.note asks"
	if v == provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED {
		why = "it was rejected: the proof does not show the change works (review.note says why); fix the scenario or the evidence"
	}
	comments, reply := "", ""
	if n := p.GetOpenCommentCount(); n > 0 {
		s := "s"
		if n == 1 {
			s = ""
		}
		comments = fmt.Sprintf(" Read the %d open review comment%s with list_comments and address each", n, s)
		if b := p.GetOpenBlockerCount(); b > 0 {
			comments += fmt.Sprintf(", the %d blocker(s) first, then major, then minor items", b)
		}
		comments += "."
		reply = " Resolve each comment you addressed (resolve_comment); reply (reply_to_comment) only when you disagree, cannot do what it asks, or need to ask something."
	}
	keeps, after := "the app and pull requests", " Then refresh the pull request's Proof section (get_pull_request_section)."
	if p.GetWithoutRepository() {
		keeps, after = "the app", " Name the new version in version, then give the user the new proof's url to review."
	}
	return fmt.Sprintf("This proof was sent back: %s.%s A reviewed proof never changes, so prove it again with create_proof and supersedes %q (it keeps %s), fresh evidence and set_proof_status.%s%s",
		why, comments, p.GetId(), keeps, reply, after)
}
