package setup

import "fmt"

// ReviewPrompt is the prompt for a reviewer agent: the MCP review_proof prompt and what
// `prova review` gives a headless agent. target and lane may be empty.
func ReviewPrompt(target, lane string) string {
	if target == "" {
		target = "every proof waiting for your review (list_review_queue)"
		if lane != "" {
			target = fmt.Sprintf("every proof waiting for your review in the %q lane (list_review_queue with lane %q)", lane, lane)
		}
	}
	p := fmt.Sprintf(reviewPrompt, target)
	if lane != "" {
		p += fmt.Sprintf(lanePrompt, lane, lane)
	}
	return p
}

const lanePrompt = `

You review in the %q review lane. Before reviewing, read the lane's brief (list_review_lanes for the proof's app, then get_review_lane) and follow its instructions and criteria: judge only what that lane covers, give lane %q to review_proof and the criterion id on each item.`

const reviewPrompt = `Review %s in Prova. You are the quality gate: be exact and fair, and judge what the evidence shows.

1. get_proof: read the scenario, steps, expected and actual results, the round, and earlier reviews (supersedes). On a later round, list_comments with include_resolved on the proof it supersedes and check each earlier item was really addressed.
2. view_evidence on every screenshot (and video frames at the step markers). Zoom into a region where detail matters: text, alignment, focus states.
3. Check: does each step do what it claims? Is the flow complete, with no dead ends? Is the copy clear and consistent? Is the layout aligned, spaced and on brand? Is it accessible (contrast, focus, labels)?
4. review_proof with one item per problem: severity (blocker, major, minor), category (flow, visual, copy, accessibility, other), pinned to the spot or stretch it is about, saying what good looks like. Approve only when nothing blocks the change.
5. Reply with the verdict and the proof url.`
