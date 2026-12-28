package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/setup"
)

const instructions = `Prova stores proofs that a change works: a test scenario (steps, expected and actual result, pass/fail) with evidence such as screenshots, videos, HTTP exchanges and logs, linked to the pull request it verifies.
Work without a git repository (a website or design made in a conversation, say) is proven too: see "Without a repository" below, and skip what these instructions say about pull requests and commits.
Before opening a pull request, call get_workflow for the repository: under "draft" or "draft-automerge", open a draft, never mark it ready for review or merge it yourself, and push feedback rounds to the draft.
Typical flow: create_proof (with the pull request in pull_requests) -> add_evidence for each step (start_upload for files over 8 MiB) -> set_proof_status -> put the returned pull_request_section in the pull request description.
Videos must be tagged with their steps: while recording, note the time before each action (seconds from the start of the recording) and send them as markers with the video, at least two, each titled with the action (e.g. "Open Settings", "Click Delete account", "Confirmation shown") and the proof step it shows. add_evidence and start_upload refuse a video without them. Reviewers see the markers on its timeline, jump between steps and slow playback down there.
Record videos at a person's pace, never as fast as automation allows: wait about 1 s before each action, type and click visibly (e.g. Playwright slowMo 250-500 ms, typing with a delay) and keep each result on screen for 2 s or more. A step a reviewer cannot follow proves nothing.
Explain every video with captions, the subtitles Prova shows under it: first the goal (what you are trying to achieve), then before each action what you are about to do (action) and what should happen (expect), and, where something is not as expected, what went wrong and why (problem). Talk to the reviewer in short plain sentences; do not repeat the marker titles. Plan them before recording and pause long enough to read each one (about 1 s per 17 characters). Write problem captions from what the recording really showed. add_evidence and start_upload refuse a video without them; set_video_captions replaces them.
Always add that "## Proof" section to the pull request description (proof links, screenshots embedded, video linked), replacing an earlier one; get_pull_request_section returns it again. Do not rely on Prova's pull request comment: it only appears where the Prova GitHub App is installed.
Flag every evidence item's data_source honestly: anything not "synthetic" marks the proof as possibly sensitive.
Reviewers comment on proofs, often pinned to a point on a screenshot or on a stretch of a video (from/to times). When asked to address a proof's comments: list_comments -> make the changes -> resolve_comment on each thread you addressed. Reply (reply_to_comment) only when you disagree, cannot do what it asks, or need to ask something.
Reviewers (people, or agents with the reviewer role) review proofs (review in get_proof and list_proofs): approved, changes_requested (change the code, then prove it again) or rejected (the proof does not show the change works: prove it again). A reviewed proof never changes. To answer changes_requested or rejected: read review.note and list_comments -> fix what they ask -> create_proof with supersedes set to the reviewed proof's id (it keeps the app and pull requests) -> evidence -> set_proof_status -> resolve the comments you addressed (reply only when you disagree or cannot do it).
People: an application can have reviewers who are asked on every proof, and waiting_for on a proof names who it still waits for. When the user wants someone in particular to review ("ask Ana to look at this"), pass reviewers to create_proof, or call request_review for a proof that exists; list_reviewers says who can. Everyone asked by name must approve. Only ask people the user named.
Regression checks: approved proofs are what later changes must not break. Before you build, call list_regression_checks with the repository or app and pick the scenarios your change could affect. After building, go through those again and send what happened with record_regression on the new proof: holds, broken (fix the code, unless the user wants the new behaviour) or changed (only when the change was asked for). Reviewers also see the checks you left out.
Without a repository: find the application with list_applications (without_repository says it has none) -> create_proof with its id in app, a version naming what you tested (such as "v3") and, in environment, the link where people can open it; leave out pull_requests and commit_sha -> evidence -> set_proof_status -> give the user the proof's url and ask them to review it -> read the verdict with wait_for_review, or get_proof when they are back. An approval finishes the change; answer anything else with a new proof that supersedes it. If you cannot open the page to capture it, attach it as a file, set the status to blocked and say what to check. When you pick such work up again, look for proofs sent back since: list_proofs with app and review "changes_requested" or "rejected", skipping those with superseded_by.`

func ptr[T any](v T) *T { return &v }

// apiErr turns API errors into messages an agent can act on.
func apiErr(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		switch ce.Code() {
		case connect.CodeUnauthenticated:
			return errors.New("Prova did not accept this agent's credentials; ask the user to reconnect the Prova MCP server")
		case connect.CodePermissionDenied, connect.CodeInvalidArgument, connect.CodeNotFound, connect.CodeFailedPrecondition, connect.CodeResourceExhausted:
			return errors.New(ce.Message())
		}
		return fmt.Errorf("Prova is temporarily unavailable (%s); try again shortly", ce.Code())
	}
	return fmt.Errorf("Prova is temporarily unavailable: %v", err)
}

// --- inputs ---

type StepIn struct {
	Action   string `json:"action" jsonschema:"what was done, e.g. 'Open /settings and click Save'"`
	Expected string `json:"expected,omitempty" jsonschema:"what should happen"`
	Actual   string `json:"actual,omitempty" jsonschema:"what happened"`
	Status   string `json:"status,omitempty" jsonschema:"passed, failed or blocked"`
}

type EnvironmentIn struct {
	Kind  string `json:"kind" jsonschema:"local, preview or ci"`
	URL   string `json:"url,omitempty" jsonschema:"URL the scenario ran against, e.g. a preview deployment"`
	Label string `json:"label,omitempty" jsonschema:"free text such as 'Chrome 131 on macOS'"`
}

type PullRequestIn struct {
	URL        string `json:"url,omitempty" jsonschema:"pull request URL, e.g. https://github.com/acme/web/pull/42 (alternative to repository + number)"`
	Repository string `json:"repository,omitempty" jsonschema:"OWNER/REPO"`
	Number     int    `json:"number,omitempty" jsonschema:"pull request number"`
}

func (p PullRequestIn) ref() *provav1.PullRequestRef {
	return &provav1.PullRequestRef{Url: p.URL, Repository: p.Repository, Number: int32(p.Number)}
}

func steps(in []StepIn) ([]*provav1.ProofStep, error) {
	out := make([]*provav1.ProofStep, 0, len(in))
	for i, s := range in {
		st, ok := statuses[strings.ToLower(s.Status)]
		if s.Status != "" && !ok {
			return nil, fmt.Errorf("steps[%d].status must be passed, failed or blocked", i)
		}
		out = append(out, &provav1.ProofStep{Action: s.Action, Expected: s.Expected, Actual: s.Actual, Status: st})
	}
	return out, nil
}

func environment(e *EnvironmentIn) (*provav1.Environment, error) {
	if e == nil {
		return nil, nil
	}
	k, ok := envKinds[strings.ToLower(e.Kind)]
	if !ok {
		return nil, errors.New("environment.kind must be local, preview or ci")
	}
	return &provav1.Environment{Kind: k, Url: e.URL, Label: e.Label}, nil
}

type CreateProofIn struct {
	Title          string          `json:"title" jsonschema:"the scenario in one line, e.g. 'Saving settings shows a confirmation'"`
	Summary        string          `json:"summary,omitempty" jsonschema:"what the change does and what this proof covers (markdown)"`
	Preconditions  string          `json:"preconditions,omitempty" jsonschema:"setup needed before the steps, e.g. seeded test user"`
	Steps          []StepIn        `json:"steps,omitempty" jsonschema:"ordered steps; evidence can point at a step by its number (1-based)"`
	ExpectedResult string          `json:"expected_result,omitempty"`
	ActualResult   string          `json:"actual_result,omitempty"`
	Status         string          `json:"status,omitempty" jsonschema:"draft (default), passed, failed or blocked"`
	Environment    *EnvironmentIn  `json:"environment,omitempty"`
	CommitSHA      string          `json:"commit_sha,omitempty" jsonschema:"commit the scenario ran on"`
	Version        string          `json:"version,omitempty" jsonschema:"what you tested when there is no commit, e.g. 'v3' or 'Homepage, second draft'; at most 80 bytes"`
	App            string          `json:"app,omitempty" jsonschema:"the Prova application: its id (as the repository's rule block names it) or its name, e.g. web, api or checkout; empty uses the repository's application. Without a repository, get the id from list_applications"`
	PullRequests   []PullRequestIn `json:"pull_requests,omitempty" jsonschema:"pull requests this proof verifies"`
	Supersedes     string          `json:"supersedes,omitempty" jsonschema:"id of an earlier proof this one replaces, such as a rejected one; without app or pull_requests the new proof takes the earlier one's"`
	Reviewers      []string        `json:"reviewers,omitempty" jsonschema:"people who must approve this proof, only when the user asks for someone: a name, e-mail address or id from list_reviewers, or 'me' for the user you act for. The application's own reviewers, and the people asked for the proof it supersedes, are asked without this"`
}

type UpdateProofIn struct {
	ID             string         `json:"id" jsonschema:"proof id"`
	Title          string         `json:"title,omitempty"`
	Summary        string         `json:"summary,omitempty"`
	Preconditions  string         `json:"preconditions,omitempty"`
	Steps          []StepIn       `json:"steps,omitempty" jsonschema:"replaces all steps when given"`
	ExpectedResult string         `json:"expected_result,omitempty"`
	ActualResult   string         `json:"actual_result,omitempty"`
	Environment    *EnvironmentIn `json:"environment,omitempty"`
	CommitSHA      string         `json:"commit_sha,omitempty"`
	Version        string         `json:"version,omitempty" jsonschema:"what you tested when there is no commit, e.g. 'v3'"`
	App            string         `json:"app,omitempty" jsonschema:"the Prova application: its id or its name"`
}

type SetStatusIn struct {
	ID           string `json:"id" jsonschema:"proof id"`
	Status       string `json:"status" jsonschema:"passed, failed, blocked or draft"`
	ActualResult string `json:"actual_result,omitempty" jsonschema:"what actually happened, in a sentence or two"`
}

type HTTPHeaderIn struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type HTTPExchangeIn struct {
	Method          string         `json:"method"`
	URL             string         `json:"url"`
	RequestHeaders  []HTTPHeaderIn `json:"request_headers,omitempty" jsonschema:"leave out secrets such as Authorization and cookies"`
	RequestBody     string         `json:"request_body,omitempty"`
	Status          int            `json:"status"`
	ResponseHeaders []HTTPHeaderIn `json:"response_headers,omitempty"`
	ResponseBody    string         `json:"response_body,omitempty"`
	DurationMS      int64          `json:"duration_ms,omitempty"`
}

type AddEvidenceIn struct {
	ProofID       string          `json:"proof_id"`
	Kind          string          `json:"kind" jsonschema:"screenshot, video, http_exchange, log, note or file"`
	DataSource    string          `json:"data_source" jsonschema:"synthetic (test or seeded data only), production (real user data) or unknown; anything but synthetic marks the proof possibly sensitive"`
	Step          int             `json:"step,omitempty" jsonschema:"step number this evidence belongs to (1-based); 0 for the whole proof"`
	Title         string          `json:"title,omitempty"`
	Description   string          `json:"description,omitempty"`
	Text          string          `json:"text,omitempty" jsonschema:"note (markdown) or log text"`
	HTTPExchange  *HTTPExchangeIn `json:"http_exchange,omitempty" jsonschema:"for kind http_exchange"`
	ContentBase64 string          `json:"content_base64,omitempty" jsonschema:"file content, base64, at most 8 MiB decoded; use start_upload for larger files"`
	ContentType   string          `json:"content_type,omitempty" jsonschema:"e.g. image/png; detected when empty"`
	Markers       []MarkerIn      `json:"markers,omitempty" jsonschema:"required for videos, at least 2: where each action starts (one per click, entry or result shown), so reviewers jump between steps on the video's timeline"`
	Captions      []CaptionIn     `json:"captions,omitempty" jsonschema:"required for videos: the subtitles that explain it to the reviewer. Start with a goal, then before each action say what you are about to do (action) and what should happen (expect); add a problem where something is not as expected"`
}

// MarkerIn is where a step starts in a video (a chapter).
type MarkerIn struct {
	AtSeconds float64 `json:"at_seconds" jsonschema:"seconds from the start of the video, e.g. 12.5"`
	Title     string  `json:"title" jsonschema:"what happens from this moment, e.g. 'Click Save'"`
	Step      int     `json:"step,omitempty" jsonschema:"the proof step (1-based) this part of the video shows; 0 for none"`
}

func toMarkers(in []MarkerIn) ([]*provav1.VideoMarker, error) {
	out := make([]*provav1.VideoMarker, 0, len(in))
	for i, m := range in {
		if m.AtSeconds < 0 || m.AtSeconds != m.AtSeconds {
			return nil, fmt.Errorf("markers[%d].at_seconds must be 0 or more", i)
		}
		out = append(out, &provav1.VideoMarker{StartMs: int64(m.AtSeconds*1000 + 0.5), Title: m.Title, Step: int32(m.Step)})
	}
	return out, nil
}

type SetMarkersIn struct {
	EvidenceID string     `json:"evidence_id" jsonschema:"the video's evidence id (from add_evidence, start_upload or get_proof)"`
	Markers    []MarkerIn `json:"markers" jsonschema:"where each action starts, at least 2; replaces the video's markers"`
}

// CaptionIn is a subtitle: the agent explaining the video to the reviewer.
type CaptionIn struct {
	AtSeconds float64 `json:"at_seconds" jsonschema:"seconds from the start of the video; it shows until the next caption starts"`
	Kind      string  `json:"kind" jsonschema:"goal (what you are trying to achieve), action (what you are about to do and why), expect (what should happen) or problem (what is not as expected, and why)"`
	Text      string  `json:"text" jsonschema:"one or two short plain sentences to the reviewer, at most 200 characters, e.g. 'The team address should stay the same.'"`
}

func toCaptions(in []CaptionIn) ([]*provav1.VideoCaption, error) {
	out := make([]*provav1.VideoCaption, 0, len(in))
	for i, c := range in {
		if c.AtSeconds < 0 || c.AtSeconds != c.AtSeconds {
			return nil, fmt.Errorf("captions[%d].at_seconds must be 0 or more", i)
		}
		kind, ok := captionKinds[strings.ToLower(c.Kind)]
		if !ok {
			return nil, fmt.Errorf("captions[%d].kind must be goal, action, expect or problem", i)
		}
		out = append(out, &provav1.VideoCaption{StartMs: int64(c.AtSeconds*1000 + 0.5), Kind: kind, Text: c.Text})
	}
	return out, nil
}

type SetCaptionsIn struct {
	EvidenceID string      `json:"evidence_id" jsonschema:"the video's evidence id (from add_evidence, start_upload or get_proof)"`
	Captions   []CaptionIn `json:"captions" jsonschema:"every subtitle of the video, starting with the goal; replaces the ones it has"`
}

type StartUploadIn struct {
	ProofID     string      `json:"proof_id"`
	Kind        string      `json:"kind" jsonschema:"screenshot, video, log or file"`
	DataSource  string      `json:"data_source" jsonschema:"synthetic, production or unknown"`
	Filename    string      `json:"filename" jsonschema:"local file name, used for the content type and title"`
	SizeBytes   int64       `json:"size_bytes" jsonschema:"exact file size in bytes"`
	ContentType string      `json:"content_type,omitempty"`
	Step        int         `json:"step,omitempty"`
	Title       string      `json:"title,omitempty"`
	Description string      `json:"description,omitempty"`
	Markers     []MarkerIn  `json:"markers,omitempty" jsonschema:"required for videos, at least 2: where each action starts (one per click, entry or result shown), so reviewers jump between steps on the video's timeline"`
	Captions    []CaptionIn `json:"captions,omitempty" jsonschema:"required for videos: the subtitles that explain it to the reviewer. Start with a goal, then before each action say what you are about to do (action) and what should happen (expect); add a problem where something is not as expected"`
}

type UploadStatusIn struct {
	UploadID string `json:"upload_id"`
}

type LinkIn struct {
	ProofID string `json:"proof_id"`
	PullRequestIn
	CommitSHA string `json:"commit_sha,omitempty"`
	Remove    bool   `json:"remove,omitempty" jsonschema:"true removes the link instead"`
}

type ListProofsIn struct {
	Repository        string `json:"repository,omitempty" jsonschema:"OWNER/REPO"`
	PullRequestNumber int    `json:"pull_request_number,omitempty" jsonschema:"needs repository"`
	Status            string `json:"status,omitempty" jsonschema:"draft, passed, failed or blocked"`
	App               string `json:"app,omitempty" jsonschema:"only proofs of this app"`
	Review            string `json:"review,omitempty" jsonschema:"none (not reviewed yet), approved, changes_requested or rejected"`
	PageSize          int    `json:"page_size,omitempty" jsonschema:"default 20, at most 100"`
	PageToken         string `json:"page_token,omitempty" jsonschema:"next_page_token from the previous call"`
}

type GetProofIn struct {
	ID string `json:"id" jsonschema:"proof id"`
}

type Empty struct{}

// --- outputs ---

type ProofOut struct {
	Proof    proofView `json:"proof"`
	Warnings []string  `json:"warnings,omitempty"`
	// PullRequestSection is the Markdown Proof section for the pull request description.
	PullRequestSection string `json:"pull_request_section,omitempty"`
	NextStep           string `json:"next_step,omitempty"`
}

type SectionIn struct {
	PullRequestIn
}

type SectionOut struct {
	Markdown   string `json:"markdown"`
	ProofCount int    `json:"proof_count"`
	NextStep   string `json:"next_step"`
}

type EvidenceOut struct {
	Evidence evidenceView `json:"evidence"`
	Warnings []string     `json:"warnings,omitempty"`
}

type UploadOut struct {
	Evidence    evidenceView `json:"evidence"`
	UploadID    string       `json:"upload_id"`
	UploadURL   string       `json:"upload_url"`
	UploadToken string       `json:"upload_token"`
	ExpiresAt   string       `json:"expires_at"`
	HowTo       string       `json:"how_to"`
	Warnings    []string     `json:"warnings,omitempty"`
}

type UploadStatusOut struct {
	UploadID   string `json:"upload_id"`
	EvidenceID string `json:"evidence_id"`
	Offset     int64  `json:"offset"`
	SizeBytes  int64  `json:"size_bytes"`
	State      string `json:"state"`
}

type LinkOut struct {
	Linked      bool   `json:"linked"`
	Repository  string `json:"repository"`
	Number      int    `json:"number"`
	URL         string `json:"url,omitempty"`
	Title       string `json:"title,omitempty"`
	ProofCount  int    `json:"proof_count,omitempty"`
	PassedCount int    `json:"passed_count,omitempty"`
	FailedCount int    `json:"failed_count,omitempty"`
}

type ProofListOut struct {
	Proofs        []proofView `json:"proofs"`
	NextPageToken string      `json:"next_page_token,omitempty"`
}

type RepoOut struct {
	FullName     string `json:"full_name"`
	AppInstalled bool   `json:"github_app_installed"`
	ProofCount   int    `json:"proof_count"`
	// PRWorkflow is how to open its pull requests: see get_workflow.
	PRWorkflow string `json:"pr_workflow,omitempty"`
}

type WorkflowIn struct {
	Repository string `json:"repository" jsonschema:"OWNER/REPO of the repository you are about to open a pull request in (from git remote)"`
}

type WorkflowOut struct {
	Repository string `json:"repository"`
	// Mode is the PR_WORKFLOW value: "ready", "draft", "ready-automerge" or "draft-automerge".
	Mode string `json:"mode"`
	// Workflow is the workflow's name, as people see it in Prova.
	Workflow string `json:"workflow"`
	// OpenAs, ReadyBy and MergeBy are its step choices.
	OpenAs  string `json:"open_as"`
	ReadyBy string `json:"ready_by,omitempty"`
	MergeBy string `json:"merge_by"`
	// Source is "repository", "application" or "default".
	Source       string `json:"source"`
	Application  string `json:"application,omitempty"`
	Instructions string `json:"instructions"`
}

type ConnectRepoIn struct {
	Repository  string `json:"repository" jsonschema:"OWNER/REPO of the repository you work in (from git remote)"`
	Application string `json:"application" jsonschema:"the Prova application's id (or name), as the setup prompt or rule block gives it"`
}

type ConnectRepoOut struct {
	Repository       string `json:"repository"`
	Application      string `json:"application"`
	ApplicationID    string `json:"application_id"`
	Connected        bool   `json:"connected"`
	OtherApplication string `json:"other_application,omitempty"`
	GitHubApp        bool   `json:"github_app_installed"`
	NextStep         string `json:"next_step"`
}

type AppOut struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// WithoutRepository: people review the app's proofs in Prova alone, with no pull requests.
	WithoutRepository bool     `json:"without_repository,omitempty"`
	Repositories      []string `json:"repositories,omitempty"`
	ProofCount        int      `json:"proof_count"`
}

type AppListOut struct {
	Applications []AppOut `json:"applications"`
}

type RepoListOut struct {
	Repositories []RepoOut `json:"repositories"`
}

// newServer builds the MCP server for one request, bound to the caller's API token.
func (s *Server) newServer(ctx context.Context, origin string, ti *auth.TokenInfo) *mcp.Server {
	token, team := "", ""
	var roles []string
	eventsOn := false
	if ti != nil {
		token, _ = ti.Extra["api_token"].(string)
		team, _ = ti.Extra["team_id"].(string)
		roles, _ = ti.Extra["roles"].([]string)
		eventsOn, _ = ti.Extra["events"].(bool)
	}
	instr := instructionsFor(roles)
	if eventsOn {
		instr += "\n" + eventInstructions
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "prova", Title: "Prova", Version: s.o.Version, WebsiteURL: origin,
		Icons: serverIcons(origin)}, &mcp.ServerOptions{Instructions: instr})
	if eventsOn {
		srv.AddReceivingMiddleware(advertiseEvents)
	}
	if s.o.Sancho != nil {
		srv.AddReceivingMiddleware(s.o.Sancho.Middleware())
	}
	if tc := s.teamClient(ctx, origin, team); tc != nil {
		srv.AddReceivingMiddleware(tc.Middleware())
	}
	c := s.client(origin, token)
	addTools(srv, c)
	addCommentTools(srv, c)
	addRegressionTools(srv, c)
	addReviewTools(srv, c, fetchOptions{apiURL: s.o.APIURL, origin: origin, http: s.o.HTTP, ffmpeg: s.o.FFmpeg})
	addResources(srv, c)
	addCommentPrompt(srv)
	limitToRoles(srv, roles)
	return srv
}

func addTools(srv *mcp.Server, c *apiClient) {
	mcp.AddTool(srv, &mcp.Tool{Name: "create_proof", Title: "Create proof",
		Description: "Create a proof: a test scenario showing that a change works, linked to the pull requests it verifies, or, for work without a repository, naming the version tested. Returns the proof with its id and url. Add evidence next, then set the status. To answer a proof sent back with changes requested or rejected, or to replace any reviewed proof, set supersedes to its id.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in CreateProofIn) (*mcp.CallToolResult, ProofOut, error) {
		st, err := steps(in.Steps)
		if err != nil {
			return nil, ProofOut{}, err
		}
		env, err := environment(in.Environment)
		if err != nil {
			return nil, ProofOut{}, err
		}
		status, ok := statuses[strings.ToLower(in.Status)]
		if in.Status != "" && !ok {
			return nil, ProofOut{}, errors.New("status must be draft, passed, failed or blocked")
		}
		req := &provav1.CreateProofRequest{Title: in.Title, Summary: in.Summary, Preconditions: in.Preconditions, Steps: st,
			ExpectedResult: in.ExpectedResult, ActualResult: in.ActualResult, Status: status, Environment: env, CommitSha: in.CommitSHA, App: in.App,
			Supersedes: in.Supersedes, Version: in.Version, Reviewers: in.Reviewers}
		for _, pr := range in.PullRequests {
			req.Links = append(req.Links, pr.ref())
		}
		res, err := c.proofs.CreateProof(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, ProofOut{}, apiErr(err)
		}
		return nil, ProofOut{Proof: viewProof(res.Msg.GetProof())}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "update_proof", Title: "Update proof",
		Description: "Change a proof's text, steps, environment, commit or app. Fields you leave out stay as they are; steps, when given, replace all steps. A proof that a person reviewed no longer changes: create a new proof with supersedes instead.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in UpdateProofIn) (*mcp.CallToolResult, ProofOut, error) {
		env, err := environment(in.Environment)
		if err != nil {
			return nil, ProofOut{}, err
		}
		req := &provav1.UpdateProofRequest{Id: in.ID, Title: in.Title, Summary: in.Summary, Preconditions: in.Preconditions,
			ExpectedResult: in.ExpectedResult, ActualResult: in.ActualResult, Environment: env, CommitSha: in.CommitSHA, App: in.App, Version: in.Version}
		if in.Steps != nil {
			if req.Steps, err = steps(in.Steps); err != nil {
				return nil, ProofOut{}, err
			}
			req.StepsSet = true
		}
		res, err := c.proofs.UpdateProof(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, ProofOut{}, apiErr(err)
		}
		return nil, ProofOut{Proof: viewProof(res.Msg.GetProof())}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "set_proof_status", Title: "Set proof status",
		Description: "Mark a proof passed, failed or blocked (or back to draft) once its evidence is attached. Returns warnings about anything a reviewer will miss, such as missing evidence or an unlinked proof, and pull_request_section: the Markdown Proof section (proof links, embedded screenshots, video links) to put in the pull request description. For an application without a repository it returns next_step instead: how to get the proof reviewed.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SetStatusIn) (*mcp.CallToolResult, ProofOut, error) {
		st, ok := statuses[strings.ToLower(in.Status)]
		if !ok {
			return nil, ProofOut{}, errors.New("status must be passed, failed, blocked or draft")
		}
		res, err := c.proofs.SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: in.ID, Status: st, ActualResult: in.ActualResult}))
		if err != nil {
			return nil, ProofOut{}, apiErr(err)
		}
		out := ProofOut{Proof: viewProof(res.Msg.GetProof()), Warnings: res.Msg.GetWarnings()}
		switch {
		case st == provav1.ProofStatus_PROOF_STATUS_DRAFT:
		case res.Msg.GetProof().GetWithoutRepository():
			out.NextStep = askForReview
			if w := waitingFor(res.Msg.GetProof()); len(w) > 0 {
				out.NextStep = "It waits for " + strings.Join(w, " and ") + ". " + askForReview
			}
		default:
			out.PullRequestSection, out.NextStep = proofSection(ctx, c, out.Proof)
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "add_evidence", Title: "Add evidence",
		Description: "Attach evidence to a proof: a note or log as text, an HTTP request/response as http_exchange, or a screenshot, video or file as content_base64 (at most 8 MiB; use start_upload for larger files). Always set data_source. A video must come with markers (at least 2): where each action starts, titled with the action, so reviewers jump between steps on its timeline; record it at a person's pace (pauses of 1-2 s between actions), not as a fast blur. It must also come with captions, the subtitles that explain it: the goal, then what you are about to do and what to expect, and what went wrong if anything did.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in AddEvidenceIn) (*mcp.CallToolResult, EvidenceOut, error) {
		kind, ok := evidenceKinds[strings.ToLower(in.Kind)]
		if !ok {
			return nil, EvidenceOut{}, errors.New("kind must be screenshot, video, http_exchange, log, note or file")
		}
		ds, ok := dataSources[strings.ToLower(in.DataSource)]
		if !ok {
			return nil, EvidenceOut{}, errors.New("data_source must be synthetic, production or unknown")
		}
		if err := checkVideo(kind, in.Markers, in.Captions); err != nil {
			return nil, EvidenceOut{}, err
		}
		markers, err := toMarkers(in.Markers)
		if err != nil {
			return nil, EvidenceOut{}, err
		}
		captions, err := toCaptions(in.Captions)
		if err != nil {
			return nil, EvidenceOut{}, err
		}
		req := &provav1.AddEvidenceRequest{ProofId: in.ProofID, Step: int32(in.Step), Kind: kind, Title: in.Title, Description: in.Description,
			DataSource: ds, Text: in.Text, ContentType: in.ContentType, Markers: markers, Captions: captions}
		if in.ContentBase64 != "" {
			b, err := base64.StdEncoding.DecodeString(in.ContentBase64)
			if err != nil {
				return nil, EvidenceOut{}, errors.New("content_base64 is not valid base64")
			}
			req.Content = b
		}
		if x := in.HTTPExchange; x != nil {
			h := &provav1.HttpExchange{Method: x.Method, Url: x.URL, RequestBody: x.RequestBody, Status: int32(x.Status), ResponseBody: x.ResponseBody, DurationMs: x.DurationMS}
			for _, kv := range x.RequestHeaders {
				h.RequestHeaders = append(h.RequestHeaders, &provav1.HttpHeader{Name: kv.Name, Value: kv.Value})
			}
			for _, kv := range x.ResponseHeaders {
				h.ResponseHeaders = append(h.ResponseHeaders, &provav1.HttpHeader{Name: kv.Name, Value: kv.Value})
			}
			req.HttpExchange = h
		}
		res, err := c.evidence.AddEvidence(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, EvidenceOut{}, apiErr(err)
		}
		return nil, EvidenceOut{Evidence: viewEvidence(res.Msg.GetEvidence()), Warnings: append(markerWarnings(in.Markers), captionWarnings(in.Captions)...)}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "start_upload", Title: "Start upload",
		Description: "Start a resumable upload for a large screenshot, video, log or file. Returns an upload URL and token; send the bytes with the tus protocol (the how_to field shows a ready command). The evidence becomes ready when the last byte arrives. A video must come with markers (at least 2): where each action starts, titled with the action; record it at a person's pace (pauses of 1-2 s between actions), not as a fast blur. It must also come with captions, the subtitles that explain it: the goal, then what you are about to do and what to expect, and what went wrong if anything did.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in StartUploadIn) (*mcp.CallToolResult, UploadOut, error) {
		kind, ok := evidenceKinds[strings.ToLower(in.Kind)]
		if !ok {
			return nil, UploadOut{}, errors.New("kind must be screenshot, video, log or file")
		}
		ds, ok := dataSources[strings.ToLower(in.DataSource)]
		if !ok {
			return nil, UploadOut{}, errors.New("data_source must be synthetic, production or unknown")
		}
		if err := checkVideo(kind, in.Markers, in.Captions); err != nil {
			return nil, UploadOut{}, err
		}
		markers, err := toMarkers(in.Markers)
		if err != nil {
			return nil, UploadOut{}, err
		}
		captions, err := toCaptions(in.Captions)
		if err != nil {
			return nil, UploadOut{}, err
		}
		res, err := c.evidence.CreateUpload(ctx, connect.NewRequest(&provav1.CreateUploadRequest{ProofId: in.ProofID, Step: int32(in.Step), Kind: kind,
			Title: in.Title, Description: in.Description, DataSource: ds, ContentType: in.ContentType, SizeBytes: in.SizeBytes, Filename: in.Filename, Markers: markers, Captions: captions}))
		if err != nil {
			return nil, UploadOut{}, apiErr(err)
		}
		m := res.Msg
		name := in.Filename
		if name == "" {
			name = "FILE"
		}
		return nil, UploadOut{
			Evidence: viewEvidence(m.GetEvidence()), UploadID: m.GetUploadId(), UploadURL: m.GetUploadUrl(), UploadToken: m.GetUploadToken(),
			ExpiresAt: m.GetExpireTime().AsTime().UTC().Format("2006-01-02T15:04:05Z"),
			HowTo: "Run: PROVA_UPLOAD_TOKEN=" + m.GetUploadToken() + " go run github.com/nomukaiki/prova-observer/cmd/prova@latest upload " + m.GetUploadUrl() + " " + shellQuote(name) + "\n" +
				"Or send it in one request: curl -X PATCH -H 'Tus-Resumable: 1.0.0' -H 'Upload-Offset: 0' -H 'Content-Type: application/offset+octet-stream' -H 'Authorization: Bearer " + m.GetUploadToken() + "' --data-binary @" + shellQuote(name) + " " + m.GetUploadUrl() + "\n" +
				"If it is interrupted, call get_upload_status for the offset and resume from there.",
			Warnings: append(markerWarnings(in.Markers), captionWarnings(in.Captions)...),
		}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "set_video_markers", Title: "Set video markers",
		Description: "Set where each action starts in a video already attached to a proof (replaces its markers; at least 2, each titled with the action). Reviewers see the markers on the video's timeline, jump between steps and pin comments to stretches of it. Use it to fix a video whose steps are missing or wrong; send markers with add_evidence or start_upload in the first place.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SetMarkersIn) (*mcp.CallToolResult, EvidenceOut, error) {
		if err := checkVideoMarkers(provav1.EvidenceKind_EVIDENCE_KIND_VIDEO, in.Markers); err != nil {
			return nil, EvidenceOut{}, err
		}
		markers, err := toMarkers(in.Markers)
		if err != nil {
			return nil, EvidenceOut{}, err
		}
		res, err := c.evidence.SetVideoMarkers(ctx, connect.NewRequest(&provav1.SetVideoMarkersRequest{Id: in.EvidenceID, Markers: markers}))
		if err != nil {
			return nil, EvidenceOut{}, apiErr(err)
		}
		return nil, EvidenceOut{Evidence: viewEvidence(res.Msg.GetEvidence()), Warnings: markerWarnings(in.Markers)}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "set_video_captions", Title: "Set video captions",
		Description: "Set the subtitles of a video already attached to a proof (replaces them all). They explain the video to the reviewer: the goal first, then before each action what you are about to do and what to expect, and, where something is not as expected, what went wrong. Use it to fix subtitles that are missing, wrong or too quick to read; send captions with add_evidence or start_upload in the first place.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SetCaptionsIn) (*mcp.CallToolResult, EvidenceOut, error) {
		if err := checkVideoCaptions(provav1.EvidenceKind_EVIDENCE_KIND_VIDEO, in.Captions); err != nil {
			return nil, EvidenceOut{}, err
		}
		captions, err := toCaptions(in.Captions)
		if err != nil {
			return nil, EvidenceOut{}, err
		}
		res, err := c.evidence.SetVideoCaptions(ctx, connect.NewRequest(&provav1.SetVideoCaptionsRequest{Id: in.EvidenceID, Captions: captions}))
		if err != nil {
			return nil, EvidenceOut{}, apiErr(err)
		}
		return nil, EvidenceOut{Evidence: viewEvidence(res.Msg.GetEvidence()), Warnings: captionWarnings(in.Captions)}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_upload_status", Title: "Get upload status",
		Description: "Show how many bytes of an upload have arrived and whether its evidence is ready.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in UploadStatusIn) (*mcp.CallToolResult, UploadStatusOut, error) {
		res, err := c.evidence.GetUpload(ctx, connect.NewRequest(&provav1.GetUploadRequest{UploadId: in.UploadID}))
		if err != nil {
			return nil, UploadStatusOut{}, apiErr(err)
		}
		m := res.Msg
		return nil, UploadStatusOut{UploadID: m.GetUploadId(), EvidenceID: m.GetEvidenceId(), Offset: m.GetOffset(), SizeBytes: m.GetSizeBytes(), State: enumName(m.GetState().String(), "EVIDENCE_STATE_")}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "link_pull_request", Title: "Link pull request",
		Description: "Link a proof to a GitHub pull request (by url, or repository and number), or remove the link with remove: true. Linked proofs appear in get_pull_request_section and, where the Prova GitHub App is installed, in its pull request comment.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in LinkIn) (*mcp.CallToolResult, LinkOut, error) {
		if in.Remove {
			if _, err := c.repos.UnlinkPullRequest(ctx, connect.NewRequest(&provav1.UnlinkPullRequestRequest{ProofId: in.ProofID, PullRequest: in.ref()})); err != nil {
				return nil, LinkOut{}, apiErr(err)
			}
			return nil, LinkOut{Linked: false, Repository: in.Repository, Number: in.Number, URL: in.URL}, nil
		}
		res, err := c.repos.LinkPullRequest(ctx, connect.NewRequest(&provav1.LinkPullRequestRequest{ProofId: in.ProofID, PullRequest: in.ref(), CommitSha: in.CommitSHA}))
		if err != nil {
			return nil, LinkOut{}, apiErr(err)
		}
		pr := res.Msg.GetPullRequest()
		return nil, LinkOut{Linked: true, Repository: pr.GetRepository(), Number: int(pr.GetNumber()), URL: pr.GetUrl(), Title: pr.GetTitle(),
			ProofCount: int(pr.GetProofCount()), PassedCount: int(pr.GetPassedCount()), FailedCount: int(pr.GetFailedCount())}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_proofs", Title: "List proofs",
		Description: "List proofs, newest first, optionally for one repository, pull request or app, with one status, or with one review (none, approved, changes_requested or rejected). Each proof carries its review and the proofs it supersedes or is superseded by. Evidence is not included; use get_proof for that.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListProofsIn) (*mcp.CallToolResult, ProofListOut, error) {
		st, ok := statuses[strings.ToLower(in.Status)]
		if in.Status != "" && !ok {
			return nil, ProofListOut{}, errors.New("status must be draft, passed, failed or blocked")
		}
		rv, ok := reviewFilters[strings.ToLower(in.Review)]
		if in.Review != "" && !ok {
			return nil, ProofListOut{}, errors.New("review must be none, approved, changes_requested or rejected")
		}
		res, err := c.proofs.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: in.Repository, PullRequestNumber: int32(in.PullRequestNumber),
			Status: st, App: in.App, Review: rv, PageSize: int32(in.PageSize), PageToken: in.PageToken}))
		if err != nil {
			return nil, ProofListOut{}, apiErr(err)
		}
		out := ProofListOut{Proofs: []proofView{}, NextPageToken: res.Msg.GetNextPageToken()}
		for _, p := range res.Msg.GetProofs() {
			out.Proofs = append(out.Proofs, viewProof(p))
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_proof", Title: "Get proof",
		Description: "Read one proof with its steps, links, evidence and review (approved, changes_requested or rejected, by whom, with the reviewer's note), whether a person closed it, and the proofs it supersedes or is superseded by. A proof a person sent back (changes_requested or rejected) carries next_step: what to do to answer it. Evidence urls download the files for 15 minutes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in GetProofIn) (*mcp.CallToolResult, ProofOut, error) {
		res, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: in.ID}))
		if err != nil {
			return nil, ProofOut{}, apiErr(err)
		}
		return nil, ProofOut{Proof: viewProof(res.Msg.GetProof())}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_pull_request_section", Title: "Get pull request section",
		Description: "Return the Markdown \"## Proof\" section for a pull request description: every proof linked to the pull request with its status and link, synthetic screenshots embedded and videos linked. Put it in the description, replacing any earlier Proof section, whenever proofs change.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SectionIn) (*mcp.CallToolResult, SectionOut, error) {
		repo, number, err := in.repoNumber()
		if err != nil {
			return nil, SectionOut{}, err
		}
		proofs, err := pullRequestProofs(ctx, c, repo, number)
		if err != nil {
			return nil, SectionOut{}, err
		}
		if len(proofs) == 0 {
			return nil, SectionOut{}, fmt.Errorf("no proofs are linked to %s#%d; link them with create_proof's pull_requests or link_pull_request", repo, number)
		}
		return nil, SectionOut{Markdown: renderSection(proofs), ProofCount: len(proofs), NextStep: sectionHowTo}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "connect_repository", Title: "Connect repository",
		Description: "Connect the repository you work in to a Prova application, when setting Prova up. A repository without an application joins it; one that belongs to another application stays there (a person can move it in Prova), and proofs that name this application in create_proof's app still go to it.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ConnectRepoIn) (*mcp.CallToolResult, ConnectRepoOut, error) {
		res, err := c.apps.ConnectRepository(ctx, connect.NewRequest(&provav1.ConnectRepositoryRequest{Repository: in.Repository, Application: in.Application}))
		if err != nil {
			return nil, ConnectRepoOut{}, apiErr(err)
		}
		m := res.Msg
		out := ConnectRepoOut{Repository: m.GetRepository().GetFullName(), Application: m.GetApplication().GetName(), ApplicationID: m.GetApplication().GetId(),
			Connected: m.GetConnected(), OtherApplication: m.GetOtherApplication(), GitHubApp: m.GetRepository().GetAppInstalled()}
		switch {
		case !out.Connected:
			out.NextStep = fmt.Sprintf("%s belongs to %q. Set app to %q on create_proof so this repository's proofs go to %q, and tell the user they can move the repository in Prova.", out.Repository, out.OtherApplication, out.ApplicationID, out.Application)
		default:
			out.NextStep = fmt.Sprintf("%s is connected to %q. Set app to %q on create_proof.", out.Repository, out.Application, out.ApplicationID)
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "get_workflow", Title: "Get pull request workflow",
		Description: "Before opening a pull request, ask how to open it and follow the returned instructions: whether to open it ready for review or as a draft (drafts run no CI, so check, build and publish proofs locally and push feedback rounds to the draft), who marks a draft ready (a person, or you once its proof is approved), and who merges (a person, or it merges itself once its checks pass). The team sets the workflow per application or repository in Prova.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in WorkflowIn) (*mcp.CallToolResult, WorkflowOut, error) {
		res, err := c.repos.GetPullRequestWorkflow(ctx, connect.NewRequest(&provav1.GetPullRequestWorkflowRequest{Repository: in.Repository}))
		if err != nil {
			return nil, WorkflowOut{}, apiErr(err)
		}
		m := res.Msg
		w := m.GetWorkflow()
		return nil, WorkflowOut{Repository: m.GetRepository(), Mode: m.GetMode(), Source: m.GetSource(), Application: m.GetApplication(),
			Workflow: w.GetName(), OpenAs: w.GetOpenAs(), ReadyBy: w.GetReadyBy(), MergeBy: w.GetMergeBy(),
			Instructions: setup.WorkflowInstructions(w.GetOpenAs(), w.GetReadyBy(), w.GetMergeBy())}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_applications", Title: "List applications",
		Description: "List the team's applications with their ids, for create_proof's app, and their repositories. without_repository marks an application whose work has no git repository: name a version on its proofs instead of a commit and pull request, and people review them in Prova.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ Empty) (*mcp.CallToolResult, AppListOut, error) {
		res, err := c.apps.ListApplications(ctx, connect.NewRequest(&provav1.ListApplicationsRequest{}))
		if err != nil {
			return nil, AppListOut{}, apiErr(err)
		}
		out := AppListOut{Applications: []AppOut{}}
		for _, a := range res.Msg.GetApplications() {
			v := AppOut{ID: a.GetId(), Name: a.GetName(), Description: a.GetDescription(), ProofCount: int(a.GetProofCount()),
				WithoutRepository: a.GetWithoutRepository() && len(a.GetRepositories()) == 0}
			for _, r := range a.GetRepositories() {
				v.Repositories = append(v.Repositories, r.GetFullName())
			}
			out.Applications = append(out.Applications, v)
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "list_repositories", Title: "List repositories",
		Description: "List the repositories this team has proofs for, whether the Prova GitHub App can comment on their pull requests, and their pull request workflow (see get_workflow).",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ Empty) (*mcp.CallToolResult, RepoListOut, error) {
		res, err := c.repos.ListRepositories(ctx, connect.NewRequest(&provav1.ListRepositoriesRequest{}))
		if err != nil {
			return nil, RepoListOut{}, apiErr(err)
		}
		out := RepoListOut{Repositories: []RepoOut{}}
		for _, r := range res.Msg.GetRepositories() {
			out.Repositories = append(out.Repositories, RepoOut{FullName: r.GetFullName(), AppInstalled: r.GetAppInstalled(), ProofCount: int(r.GetProofCount()), PRWorkflow: r.GetPrWorkflow()})
		}
		return nil, out, nil
	})
}

// repoNumber reads OWNER/REPO and the number from the fields or the pull request URL.
func (p PullRequestIn) repoNumber() (string, int, error) {
	if p.Repository != "" && p.Number > 0 {
		return p.Repository, p.Number, nil
	}
	u := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(p.URL, "https://"), "http://"), "/")
	parts := strings.Split(u, "/")
	if len(parts) >= 5 && parts[0] == "github.com" && parts[3] == "pull" {
		var n int
		if _, err := fmt.Sscanf(parts[4], "%d", &n); err == nil && n > 0 {
			return parts[1] + "/" + parts[2], n, nil
		}
	}
	return "", 0, errors.New("give the pull request as url, or repository (OWNER/REPO) and number")
}

// pullRequestProofs reads every proof linked to a pull request, with evidence.
func pullRequestProofs(ctx context.Context, c *apiClient, repo string, number int) ([]proofView, error) {
	var out []proofView
	token := ""
	for {
		res, err := c.proofs.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, PullRequestNumber: int32(number), PageSize: 100, PageToken: token}))
		if err != nil {
			return nil, apiErr(err)
		}
		for _, p := range res.Msg.GetProofs() {
			full, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
			if err != nil {
				return nil, apiErr(err)
			}
			out = append(out, viewProof(full.Msg.GetProof()))
		}
		token = res.Msg.GetNextPageToken()
		if token == "" || len(out) >= 50 {
			break
		}
	}
	// Oldest first, so the section reads in the order the work was proven.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// askForReview follows set_proof_status for a proof without a repository: with no pull
// request to carry it, the agent brings the person to the proof and reads the verdict back.
const askForReview = "Give the user this proof's url and ask them to review it in Prova: there is no pull request to find it from. Then learn the verdict with wait_for_review, or with get_proof when they are back. Approved: the change is finished. Changes requested or rejected: read review.note and list_comments, fix it, and publish a new proof with supersedes set to this one's id."

// proofSection is the Proof section after a status change: the whole section of the
// pull request when the proof is linked to exactly one, otherwise this proof alone.
func proofSection(ctx context.Context, c *apiClient, p proofView) (string, string) {
	if len(p.Links) == 1 && p.Links[0].PullRequestNumber > 0 {
		if proofs, err := pullRequestProofs(ctx, c, p.Links[0].Repository, p.Links[0].PullRequestNumber); err == nil && len(proofs) > 0 {
			return renderSection(proofs), sectionHowTo
		}
	}
	return renderSection([]proofView{p}), sectionHowTo + " With several proofs, call get_pull_request_section for the whole section."
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

const proveChange = `Prove that the change in %s works, and publish the proof to Prova.

1. Read the change and decide the scenarios a reviewer would want to see working (usually one to three). One proof per scenario.
2. For each scenario, call create_proof with a one-line title, the steps you will follow, the expected result, the environment (local, preview or ci) and the pull request in pull_requests. For work without a repository, leave the pull request out and give the application in app (list_applications) and a version naming what you tested.
3. Run the scenario for real. Capture evidence as you go: screenshots or a short video for UI, http_exchange for API calls (leave out Authorization headers and cookies), logs for background work. Attach each with add_evidence (start_upload for files over 8 MiB), pointing at the step it shows. For a video, record at a person's pace (about 1 s before each action, 2 s on each result), note when each action starts and send those times as markers (at least 2, titled with the action), and explain it with captions: the goal, what you are about to do, what to expect, and what went wrong if anything did. Set data_source to synthetic only if every value in it is test data.
   Then go through the approved scenarios this change could affect (list_regression_checks) and record each with record_regression.
4. Call set_proof_status with passed, failed or blocked and a one-sentence actual_result. Read the warnings it returns and fix what you can.
5. Put the pull_request_section it returns (or get_pull_request_section's markdown) in the pull request description, replacing any earlier "## Proof" section. Do this even when Prova comments on the pull request. Without a repository there is no section: ask for a review of the proof instead, as next_step says.
6. Reply with the proof urls.

Do not mark a proof passed without evidence, and report failures as failed rather than leaving them out.`

func addResources(srv *mcp.Server, c *apiClient) {
	srv.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: "prova://proofs/{id}", Name: "proof", Title: "Prova proof", MIMEType: "application/json",
		Description: "A proof with its steps, links and evidence."},
		func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			id := strings.TrimPrefix(req.Params.URI, "prova://proofs/")
			res, err := c.proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: id}))
			if err != nil {
				var ce *connect.Error
				if errors.As(err, &ce) && (ce.Code() == connect.CodeNotFound || ce.Code() == connect.CodeInvalidArgument) {
					return nil, mcp.ResourceNotFoundError(req.Params.URI)
				}
				return nil, apiErr(err)
			}
			b, _ := json.MarshalIndent(viewProof(res.Msg.GetProof()), "", "  ")
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "application/json", Text: string(b)}}}, nil
		})
	srv.AddPrompt(&mcp.Prompt{Name: "prove_change", Title: "Prove a change",
		Description: "Test a pull request's change and publish proofs with evidence to Prova.",
		Arguments:   []*mcp.PromptArgument{{Name: "pull_request", Description: "pull request URL, e.g. https://github.com/acme/web/pull/42", Required: false}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		target := req.Params.Arguments["pull_request"]
		if target == "" {
			target = "the current branch's pull request (or, without a repository, in this conversation)"
		}
		return &mcp.GetPromptResult{Description: "Prove a change with Prova", Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{Text: fmt.Sprintf(proveChange, target)}},
		}}, nil
	})
}

// serverIcons is Prova's mark as served by the web UI (web/public), for clients that show
// the server's icon (MCP 2025-11-25 serverInfo.icons).
func serverIcons(origin string) []mcp.Icon {
	return []mcp.Icon{
		{Source: origin + "/logo.svg", MIMEType: "image/svg+xml", Sizes: []string{"any"}},
		{Source: origin + "/icon-512.png", MIMEType: "image/png", Sizes: []string{"512x512"}},
		{Source: origin + "/apple-touch-icon.png", MIMEType: "image/png", Sizes: []string{"180x180"}},
	}
}
