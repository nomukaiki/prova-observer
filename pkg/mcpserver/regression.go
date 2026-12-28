package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// Regression checks (ADR 0058): the approved scenarios an agent goes through again when its
// change could affect them.

type ListRegressionIn struct {
	Repository string `json:"repository,omitempty" jsonschema:"OWNER/REPO you work in: its application's checks. Give this or app"`
	App        string `json:"app,omitempty" jsonschema:"the Prova application, by id or name; for work without a repository"`
}

// checkView is one approved scenario, with what a later run needs to repeat it.
type checkView struct {
	CheckID        string     `json:"check_id"`
	Title          string     `json:"title"`
	URL            string     `json:"url"`
	Preconditions  string     `json:"preconditions,omitempty"`
	Steps          []stepView `json:"steps,omitempty"`
	ExpectedResult string     `json:"expected_result,omitempty"`
	ApprovedAt     string     `json:"approved_at,omitempty"`
	Links          []linkView `json:"links,omitempty"`
	// Screenshots are up to three of the approved ones; view_evidence shows them.
	Screenshots []checkShotView `json:"screenshots,omitempty"`
}

type checkShotView struct {
	EvidenceID string `json:"evidence_id"`
	Title      string `json:"title,omitempty"`
	Step       int    `json:"step,omitempty"`
}

type ListRegressionOut struct {
	App      string      `json:"app"`
	Checks   []checkView `json:"checks"`
	NextStep string      `json:"next_step"`
}

type RegressionResultIn struct {
	CheckID     string   `json:"check_id" jsonschema:"the check's id from list_regression_checks"`
	Result      string   `json:"result" jsonschema:"holds (same outcome as approved), broken (this change breaks it), changed (this change replaces that behaviour, as the user asked) or none (removes a result)"`
	Note        string   `json:"note,omitempty" jsonschema:"what you saw; required for broken and changed: say what is different now"`
	EvidenceIDs []string `json:"evidence_ids,omitempty" jsonschema:"evidence on the new proof that shows it, from add_evidence"`
}

type RecordRegressionIn struct {
	ProofID string               `json:"proof_id" jsonschema:"the new proof, not reviewed yet"`
	Results []RegressionResultIn `json:"results" jsonschema:"one per check you went through again; other results on the proof stay"`
}

type RecordRegressionOut struct {
	Regression *regressionView `json:"regression,omitempty"`
	NextStep   string          `json:"next_step"`
}

type regressionView struct {
	Results []regressionResultView `json:"results,omitempty"`
	// NotChecked are the application's checks without a result; reviewers see them.
	NotChecked []refView `json:"not_checked,omitempty"`
}

type regressionResultView struct {
	Check       refView  `json:"check"`
	Result      string   `json:"result"`
	Note        string   `json:"note,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
}

func viewRegression(r *provav1.ProofRegression) *regressionView {
	if r == nil {
		return nil
	}
	out := &regressionView{}
	for _, x := range r.GetResults() {
		out.Results = append(out.Results, regressionResultView{Check: viewRef(x.GetCheck()), Result: enumName(x.GetResult().String(), "REGRESSION_RESULT_"),
			Note: x.GetNote(), EvidenceIDs: x.GetEvidenceIds()})
	}
	for _, c := range r.GetNotChecked() {
		out.NotChecked = append(out.NotChecked, viewRef(c))
	}
	return out
}

var regressionResults = map[string]provav1.RegressionResult{
	"holds": provav1.RegressionResult_REGRESSION_RESULT_HOLDS, "broken": provav1.RegressionResult_REGRESSION_RESULT_BROKEN,
	"changed": provav1.RegressionResult_REGRESSION_RESULT_CHANGED, "none": provav1.RegressionResult_REGRESSION_RESULT_UNSPECIFIED,
}

func viewCheck(p *provav1.Proof) checkView {
	v := viewProof(p)
	out := checkView{CheckID: v.ID, Title: v.Title, URL: v.URL, Preconditions: v.Preconditions, ExpectedResult: v.ExpectedResult, Links: v.Links}
	if v.Review != nil {
		out.ApprovedAt = v.Review.ReviewedAt
	}
	for _, st := range v.Steps {
		out.Steps = append(out.Steps, stepView{Number: st.Number, Action: st.Action, Expected: st.Expected})
	}
	for _, e := range p.GetPreviews() {
		out.Screenshots = append(out.Screenshots, checkShotView{EvidenceID: e.GetId(), Title: e.GetTitle(), Step: int(e.GetStep())})
	}
	return out
}

func regressionNextStep(r *provav1.ProofRegression) string {
	var broken []string
	for _, x := range r.GetResults() {
		if x.GetResult() == provav1.RegressionResult_REGRESSION_RESULT_BROKEN {
			broken = append(broken, fmt.Sprintf("%q", x.GetCheck().GetTitle()))
		}
	}
	var out []string
	if len(broken) > 0 {
		out = append(out, "Your change breaks "+strings.Join(broken, ", ")+". Fix the code, go through it again and record it once more. If the user asked for the new behaviour, record changed instead.")
	}
	if n := len(r.GetNotChecked()); n > 0 {
		out = append(out, fmt.Sprintf("%d approved scenario(s) have no result: go through those your change could affect. The reviewer sees the rest as not checked.", n))
	}
	if len(out) == 0 {
		return "Every check has a result. Finish the evidence, then call set_proof_status."
	}
	return strings.Join(out, " ")
}

func addRegressionTools(srv *mcp.Server, c *apiClient) {
	mcp.AddTool(srv, &mcp.Tool{Name: "list_regression_checks", Title: "List regression checks",
		Description: "List the approved scenarios of an application that a new change must not break, with their steps and expected results. Call it before you build: treat the ones your change could affect as acceptance criteria, go through them again afterwards, and send what happened with record_regression.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListRegressionIn) (*mcp.CallToolResult, ListRegressionOut, error) {
		if in.App == "" && in.Repository == "" {
			return nil, ListRegressionOut{}, errors.New("give the repository (OWNER/REPO) or the app")
		}
		res, err := c.proofs.ListRegressionChecks(ctx, connect.NewRequest(&provav1.ListRegressionChecksRequest{App: in.App, Repository: in.Repository}))
		if err != nil {
			return nil, ListRegressionOut{}, apiErr(err)
		}
		out := ListRegressionOut{App: res.Msg.GetApp(), Checks: []checkView{}}
		for _, p := range res.Msg.GetChecks() {
			out.Checks = append(out.Checks, viewCheck(p))
		}
		out.NextStep = "Pick the scenarios your change could affect and keep them working. After building, go through each one again, attach what you saw to the new proof, and call record_regression."
		if len(out.Checks) == 0 {
			out.NextStep = "This application has no approved scenarios to keep yet."
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{Name: "record_regression", Title: "Record regression results",
		Description: "Record on a new proof what happened when you went through approved scenarios again: holds, broken or changed. Only record what you ran. The reviewer sees each result next to the approved screenshots, and the checks you left out. Record changed only when the user asked for the new behaviour: once the proof is approved and its pull request merged, that check is retired.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RecordRegressionIn) (*mcp.CallToolResult, RecordRegressionOut, error) {
		req := &provav1.RecordRegressionResultsRequest{Id: in.ProofID}
		for i, r := range in.Results {
			v, ok := regressionResults[strings.ToLower(strings.TrimSpace(r.Result))]
			if !ok {
				return nil, RecordRegressionOut{}, fmt.Errorf("results[%d].result must be holds, broken, changed or none", i)
			}
			req.Results = append(req.Results, &provav1.RegressionResultInput{CheckId: r.CheckID, Result: v, Note: r.Note, EvidenceIds: r.EvidenceIDs})
		}
		res, err := c.proofs.RecordRegressionResults(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, RecordRegressionOut{}, apiErr(err)
		}
		r := res.Msg.GetProof().GetRegression()
		return nil, RecordRegressionOut{Regression: viewRegression(r), NextStep: regressionNextStep(r)}, nil
	})
}
