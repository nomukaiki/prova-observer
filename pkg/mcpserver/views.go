package mcpserver

import (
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
	App              string         `json:"app,omitempty"`
	Author           string         `json:"author,omitempty"`
	Steps            []stepView     `json:"steps,omitempty"`
	Links            []linkView     `json:"links,omitempty"`
	Evidence         []evidenceView `json:"evidence,omitempty"`
	EvidenceCount    int            `json:"evidence_count"`
	OpenComments     int            `json:"open_comments,omitempty"`
	UpdatedAt        string         `json:"updated_at,omitempty"`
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
	return evidenceView{
		ID: e.GetId(), Kind: enumName(e.GetKind().String(), "EVIDENCE_KIND_"), Step: int(e.GetStep()), Title: e.GetTitle(),
		DataSource: ds, State: enumName(e.GetState().String(), "EVIDENCE_STATE_"), ContentType: e.GetContentType(),
		SizeBytes: e.GetSizeBytes(), URL: e.GetUrl(), EmbedURL: e.GetEmbedUrl(),
	}
}

func viewProof(p *provav1.Proof) proofView {
	v := proofView{
		ID: p.GetId(), Title: p.GetTitle(), Status: enumName(p.GetStatus().String(), "PROOF_STATUS_"),
		Sensitivity: enumName(p.GetSensitivity().String(), "SENSITIVITY_"), URL: p.GetUrl(), Summary: p.GetSummary(),
		Preconditions: p.GetPreconditions(), ExpectedResult: p.GetExpectedResult(), ActualResult: p.GetActualResult(),
		Environment: enumName(p.GetEnvironment().GetKind().String(), "ENVIRONMENT_KIND_"), EnvironmentURL: p.GetEnvironment().GetUrl(),
		EnvironmentLabel: p.GetEnvironment().GetLabel(), CommitSHA: p.GetCommitSha(), App: p.GetApp(), Author: p.GetAuthor().GetDisplayName(),
		EvidenceCount: int(p.GetEvidenceCount()), OpenComments: int(p.GetOpenCommentCount()),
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
	return v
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
