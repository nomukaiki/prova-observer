package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/experts"
	"github.com/nomukaiki/prova-observer/pkg/setup"
)

// Headless reviewers (ADR 0044): `prova review` runs a reviewer agent on proofs waiting in a
// lane, with the lane's brief, wherever the command runs (a laptop, CI, a cron job).

const reviewUsage = `usage: prova review [--proof ID] [--lane NAME] [--app APP] [--watch] [--every 60s] [--agent CMD] [--print-prompt]

Runs a reviewer agent on proofs waiting for review. PROVA_TOKEN must be the agent token of an
MCP client with the reviewer role. By default the agent is Claude Code (claude -p) with
Prova's MCP server; --agent runs any command instead, with the prompt on stdin and in
PROVA_REVIEW_PROMPT.`

func review(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, reviewUsage) }
	proof := fs.String("proof", "", "review this proof only")
	lane := fs.String("lane", "", "review in this lane (its name)")
	app := fs.String("app", "", "only proofs of this app")
	watch := fs.Bool("watch", false, "keep reviewing new proofs until stopped")
	every := fs.Duration("every", time.Minute, "with --watch: how often to look for new proofs")
	agent := fs.String("agent", "", "command that runs the reviewer agent (default: claude -p with Prova's MCP server)")
	printPrompt := fs.Bool("print-prompt", false, "print the prompt for one proof (or the queue) and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *printPrompt {
		target := ""
		if *proof != "" {
			target = "proof " + *proof
		}
		fmt.Println(setup.ReviewPrompt(target, *lane))
		return nil
	}
	hc, api, err := clients()
	if err != nil {
		return err
	}
	base, _ := baseURL()
	proofs := provav1connect.NewProofServiceClient(hc, api)
	me, err := provav1connect.NewAccessServiceClient(hc, api).GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil {
		return err
	}
	if me.Msg.GetKind() != "agent" {
		return errors.New("PROVA_TOKEN must be the agent token of an MCP client with the reviewer role (Settings > MCP clients)")
	}
	run := func(target string) error {
		prompt := setup.ReviewPrompt(target, *lane)
		fmt.Fprintf(os.Stderr, "prova: reviewing %s\n", target)
		return runAgent(ctx, *agent, base, prompt)
	}
	if *proof != "" {
		return run("proof " + *proof)
	}
	tried := map[string]bool{}
	for {
		queue, err := waiting(ctx, proofs, me.Msg.GetId(), *app, *lane)
		if err != nil {
			return err
		}
		n := 0
		for _, p := range queue {
			if tried[p.GetId()] {
				continue
			}
			tried[p.GetId()] = true
			n++
			if err := run(fmt.Sprintf("proof %s (%s)", p.GetId(), p.GetUrl())); err != nil {
				fmt.Fprintf(os.Stderr, "prova: the agent failed on %s: %v\n", p.GetId(), err)
			}
		}
		if !*watch {
			if n == 0 {
				fmt.Fprintln(os.Stderr, "prova: nothing waits for review")
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(*every):
		}
	}
}

// waiting lists finished proofs with no verdict, built by another client, that still wait
// for a verdict in lane (any lane when empty, or none when the app has no lanes).
func waiting(ctx context.Context, proofs provav1connect.ProofServiceClient, me, app, lane string) ([]*provav1.Proof, error) {
	res, err := proofs.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{App: app, PageSize: 50, Review: provav1.ReviewFilter_REVIEW_FILTER_NOT_REVIEWED}))
	if err != nil {
		return nil, err
	}
	var out []*provav1.Proof
	for _, p := range res.Msg.GetProofs() {
		if p.GetStatus() == provav1.ProofStatus_PROOF_STATUS_DRAFT || len(p.GetSupersededBy()) > 0 ||
			(p.GetAuthor().GetKind() == provav1.AuthorKind_AUTHOR_KIND_AGENT && p.GetAuthor().GetId() == me) {
			continue
		}
		full, err := proofs.GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
		if err != nil {
			continue
		}
		lanes := full.Msg.GetProof().GetLanes()
		if len(lanes) == 0 {
			if lane == "" {
				out = append(out, p)
			}
			continue
		}
		for _, l := range lanes {
			if (lane == "" || strings.EqualFold(l.GetName(), lane)) && l.GetAgentReview() == nil && l.GetPersonReview() == nil {
				out = append(out, p)
				break
			}
		}
	}
	return out, nil
}

// runAgent runs the reviewer agent with prompt. The token stays in the environment: the
// MCP configuration only names ${PROVA_TOKEN}.
func runAgent(ctx context.Context, agent, base, prompt string) error {
	var cmd *exec.Cmd
	if agent != "" {
		cmd = exec.CommandContext(ctx, "sh", "-c", agent)
		cmd.Stdin = strings.NewReader(prompt)
	} else {
		mcpURL := os.Getenv("PROVA_MCP_URL")
		if mcpURL == "" {
			mcpURL = base + "/mcp"
		}
		cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"prova": map[string]any{
			"type": "http", "url": mcpURL, "headers": map[string]string{"Authorization": "Bearer ${PROVA_TOKEN}"},
		}}})
		if _, err := exec.LookPath("claude"); err != nil {
			return errors.New("claude (Claude Code) is not installed: install it, or pass --agent with another agent's command")
		}
		cmd = exec.CommandContext(ctx, "claude", "-p", prompt, "--mcp-config", string(cfg), "--strict-mcp-config",
			"--allowedTools", "mcp__prova__*")
	}
	cmd.Env = append(os.Environ(), "PROVA_REVIEW_PROMPT="+prompt)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

const expertUsage = `usage: prova expert check DIR`

// expert checks a review expert package before it is shared (ADR 0044).
func expert(args []string) error {
	if len(args) != 2 || args[0] != "check" {
		return errors.New(expertUsage)
	}
	pkg, err := experts.Load(os.DirFS(args[1]))
	if err != nil {
		return err
	}
	m := pkg.Manifest
	fmt.Printf("%s %s: %s\n", m.Name, m.Version, m.Title)
	fmt.Printf("  %d criteria, %d characters of instructions\n", len(m.Criteria), len([]rune(pkg.Instructions)))
	for _, c := range m.Criteria {
		fmt.Printf("  - %s: %s", c.ID, c.Title)
		if c.Severity != "" {
			fmt.Printf(" (%s)", c.Severity)
		}
		fmt.Println()
	}
	fmt.Printf("  digest %s\n", pkg.Digest)
	return nil
}
