package api_test

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

const (
	rHolds   = provav1.RegressionResult_REGRESSION_RESULT_HOLDS
	rBroken  = provav1.RegressionResult_REGRESSION_RESULT_BROKEN
	rChanged = provav1.RegressionResult_REGRESSION_RESULT_CHANGED
)

func (x *peopleEnv) checks() []string {
	x.t.Helper()
	res, err := x.builder.ListRegressionChecks(context.Background(), connect.NewRequest(&provav1.ListRegressionChecksRequest{App: x.app.GetId()}))
	if err != nil {
		x.t.Fatal(err)
	}
	var out []string
	for _, c := range res.Msg.GetChecks() {
		out = append(out, c.GetId())
	}
	return out
}

func (x *peopleEnv) record(id string, in ...*provav1.RegressionResultInput) (*provav1.Proof, error) {
	res, err := x.builder.RecordRegressionResults(context.Background(), connect.NewRequest(&provav1.RecordRegressionResultsRequest{Id: id, Results: in}))
	if err != nil {
		return nil, err
	}
	return res.Msg.GetProof(), nil
}

func (x *peopleEnv) wantChecks(when string, want ...string) {
	x.t.Helper()
	got := x.checks()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		x.t.Fatalf("%s: checks %v, want %v", when, got, want)
	}
}

// TestRegressionChecks: an approved proof is a check until an approved proof replaces or
// changes it; results are recorded on a later proof, which also names the checks left out.
func TestRegressionChecks(t *testing.T) {
	x := newPeopleEnv(t, setup(t), map[string]string{"Bob": store.RoleMember})
	ctx := context.Background()

	discount := x.prove(&provav1.CreateProofRequest{Title: "Discount", Steps: []*provav1.ProofStep{{Action: "Apply SAVE10", Expected: "44.10"}}})
	stock := x.prove(&provav1.CreateProofRequest{Title: "Stock"})
	x.wantChecks("before any approval")
	x.review("Bob", discount.GetId(), vApprove)
	if p := x.review("Bob", stock.GetId(), vApprove); p.GetRegressionCheck() != provav1.RegressionCheckState_REGRESSION_CHECK_STATE_ACTIVE {
		t.Fatalf("approved proof: %v", p.GetRegressionCheck())
	}
	x.wantChecks("both approved", discount.GetId(), stock.GetId())

	// A later proof starts with both left out.
	gift := x.prove(&provav1.CreateProofRequest{Title: "Gift wrap"})
	if n := len(gift.GetRegression().GetNotChecked()); n != 2 {
		t.Fatalf("not checked: %d", n)
	}
	for name, in := range map[string]*provav1.RegressionResultInput{
		"broken without a note": {CheckId: discount.GetId(), Result: rBroken},
		"foreign evidence":      {CheckId: discount.GetId(), Result: rHolds, EvidenceIds: []string{stock.GetId()}},
	} {
		if _, err := x.record(gift.GetId(), in); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := x.record(gift.GetId(), &provav1.RegressionResultInput{CheckId: gift.GetId(), Result: rHolds}); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("a proof that is no check: %v", err)
	}
	p, err := x.record(gift.GetId(), &provav1.RegressionResultInput{CheckId: discount.GetId(), Result: rBroken, Note: "Total is 49.00"})
	if err != nil {
		t.Fatal(err)
	}
	if r := p.GetRegression(); len(r.GetResults()) != 1 || r.GetResults()[0].GetNote() != "Total is 49.00" || len(r.GetNotChecked()) != 1 || r.GetNotChecked()[0].GetId() != stock.GetId() {
		t.Fatalf("regression: %v", r)
	}
	st, err := x.builder.SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: gift.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_PASSED}))
	if err != nil || len(st.Msg.GetWarnings()) < 2 {
		t.Fatalf("warnings: %v %v", st, err)
	}

	// Changed on purpose retires the check only once the new proof is approved, and undoing
	// the approval brings it back.
	if _, err = x.record(gift.GetId(), &provav1.RegressionResultInput{CheckId: discount.GetId(), Result: rChanged, Note: "Codes now apply after wrap"}); err != nil {
		t.Fatal(err)
	}
	x.wantChecks("changed, not approved", discount.GetId(), stock.GetId())
	x.review("Bob", gift.GetId(), vApprove)
	x.wantChecks("changed and approved", gift.GetId(), stock.GetId())
	if _, err := x.record(gift.GetId(), &provav1.RegressionResultInput{CheckId: stock.GetId(), Result: rHolds}); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("recording on a reviewed proof: %v", err)
	}
	x.review("Bob", gift.GetId(), vNone)
	x.wantChecks("approval undone", discount.GetId(), stock.GetId())

	// A replacement takes over once approved, also through one that was sent back.
	second := x.prove(&provav1.CreateProofRequest{Title: "Stock 2", Supersedes: stock.GetId()})
	if slices.ContainsFunc(second.GetRegression().GetNotChecked(), func(r *provav1.ProofRef) bool { return r.GetId() == stock.GetId() }) {
		t.Fatal("a proof is asked to check the proof it replaces")
	}
	x.review("Bob", second.GetId(), vChanges)
	x.wantChecks("replacement sent back", discount.GetId(), stock.GetId())
	third := x.prove(&provav1.CreateProofRequest{Title: "Stock 3", Supersedes: second.GetId()})
	x.review("Bob", third.GetId(), vApprove)
	x.wantChecks("replacement approved", discount.GetId(), third.GetId())

	// People take a check out and put it back; agents do not.
	set := &provav1.SetRegressionCheckRequest{Id: third.GetId(), Excluded: true}
	if _, err := x.builder.SetRegressionCheck(ctx, connect.NewRequest(set)); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent taking a check out: %v", err)
	}
	if _, err := x.by("Bob").SetRegressionCheck(ctx, connect.NewRequest(set)); err != nil {
		t.Fatal(err)
	}
	x.wantChecks("taken out", discount.GetId())
	set.Excluded = false
	if _, err := x.by("Bob").SetRegressionCheck(ctx, connect.NewRequest(set)); err != nil {
		t.Fatal(err)
	}
	x.wantChecks("put back", discount.GetId(), third.GetId())

	// Another team finds none of it.
	if _, err := x.proofs("b.test", x.agentB).ListRegressionChecks(ctx, connect.NewRequest(&provav1.ListRegressionChecksRequest{App: x.app.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("other team: %v", err)
	}
}

// TestRegressionChecksShipWithTheirPullRequest: approval alone is not enough while the pull
// request is open; the repository names the application.
func TestRegressionChecksShipWithTheirPullRequest(t *testing.T) {
	x := newPeopleEnv(t, setup(t), map[string]string{"Bob": store.RoleMember})
	ctx := context.Background()
	repo := "acme/regress" + x.suffix
	p := x.prove(&provav1.CreateProofRequest{Links: []*provav1.PullRequestRef{{Repository: repo, Number: 7}}})
	x.review("Bob", p.GetId(), vApprove)
	x.wantChecks("pull request open")
	pr, err := x.st.GetPullRequest(ctx, x.orgA, "acme", "regress"+x.suffix, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.st.UpdatePullRequestMeta(ctx, pr.ID, store.PullRequestMeta{State: "merged"}); err != nil {
		t.Fatal(err)
	}
	x.wantChecks("merged", p.GetId())

	if _, err := x.st.PG.Exec(ctx, `UPDATE repositories SET app_id = $2 WHERE org_id = $1 AND name = $3`, x.orgA, x.app.GetId(), "regress"+x.suffix); err != nil {
		t.Fatal(err)
	}
	res, err := x.builder.ListRegressionChecks(ctx, connect.NewRequest(&provav1.ListRegressionChecksRequest{Repository: repo}))
	if err != nil || len(res.Msg.GetChecks()) != 1 || res.Msg.GetApp() != x.app.GetName() {
		t.Fatalf("by repository: %v %v", res, err)
	}
}
