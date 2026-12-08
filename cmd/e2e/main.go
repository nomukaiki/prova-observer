// Command e2e runs an end-to-end simulation of Prova against a running deployment.
//
// It acts as a coding agent would: it connects to the MCP server, creates a proof linked
// to a pull request, attaches every kind of evidence (note, log, HTTP exchange, an inline
// screenshot and a large file through a resumable upload that is interrupted and
// resumed), marks the proof passed and then checks what a reviewer would see: the proof
// in list_proofs for the pull request, signed evidence links that download the exact
// bytes, tampered links refused, and the proof page served.
//
//	PROVA_URL=https://prova.example.com PROVA_TOKEN=... \
//	  go run ./cmd/e2e -pr owner/repo#123 -commit SHA -out report.json
//
// The proof it creates uses synthetic data only. The token is never printed.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type check struct {
	Step   int    `json:"step"`
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Millis int64  `json:"duration_ms"`
}

type report struct {
	Origin      string  `json:"origin"`
	PullRequest string  `json:"pull_request,omitempty"`
	Commit      string  `json:"commit,omitempty"`
	ProofID     string  `json:"proof_id,omitempty"`
	ProofURL    string  `json:"proof_url,omitempty"`
	Started     string  `json:"started"`
	Finished    string  `json:"finished"`
	Passed      bool    `json:"passed"`
	Checks      []check `json:"checks"`
}

type sim struct {
	origin string
	token  string
	hc     *http.Client
	cs     *mcp.ClientSession
	rep    report
	log    io.Writer
}

// steps are the scenario the simulated proof describes; check results fill in "actual".
var steps = []struct{ action, expected string }{
	{"Connect to <origin>/mcp without a token, then with an agent token, and list the tools", "401 with OAuth resource metadata without a token; with a token the session opens and all 10 Prova tools are listed"},
	{"create_proof with steps, environment, commit and the pull request", "The proof is created as a draft with a URL and the pull request link"},
	{"add_evidence: a note, a log and an HTTP exchange, flagged synthetic", "Each item is stored and ready"},
	{"add_evidence: a generated PNG screenshot sent inline (base64)", "The screenshot is stored, ready, with content type image/png"},
	{"start_upload a 10 MiB synthetic log, send half, stop, read get_upload_status, resume", "Status shows the half offset; after resuming the evidence is ready"},
	{"set_proof_status passed", "The proof is passed and non-production (all evidence synthetic)"},
	{"get_proof and download every signed evidence link; tamper one signature", "Downloads match the uploaded SHA-256; a tampered link is refused"},
	{"list_proofs for the pull request and open the proof page", "The proof is listed for the pull request and its page answers 200"},
}

func main() {
	pr := flag.String("pr", "", "pull request to link, owner/repo#123 or its URL")
	commit := flag.String("commit", "", "commit the simulation ran on")
	out := flag.String("out", "", "write the JSON report here")
	label := flag.String("label", "prova e2e simulation", "environment label")
	flag.Parse()

	origin := strings.TrimSuffix(os.Getenv("PROVA_URL"), "/")
	token := os.Getenv("PROVA_TOKEN")
	if origin == "" || token == "" {
		fmt.Fprintln(os.Stderr, "e2e: set PROVA_URL and PROVA_TOKEN")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	s := &sim{origin: origin, token: token, hc: &http.Client{Timeout: 2 * time.Minute}, log: os.Stderr}
	s.rep = report{Origin: origin, PullRequest: *pr, Commit: *commit, Started: now()}
	err := s.run(ctx, *pr, *commit, *label)
	s.rep.Finished = now()
	s.rep.Passed = err == nil && !slices.ContainsFunc(s.rep.Checks, func(c check) bool { return !c.OK })
	if *out != "" {
		b, _ := json.MarshalIndent(s.rep, "", "  ")
		if werr := os.WriteFile(*out, append(b, '\n'), 0o644); werr != nil {
			fmt.Fprintln(os.Stderr, "e2e:", werr)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
	}
	if !s.rep.Passed {
		fmt.Fprintln(s.log, "RESULT: failed")
		os.Exit(1)
	}
	fmt.Fprintf(s.log, "RESULT: passed — %s\n", s.rep.ProofURL)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func (s *sim) record(step int, name string, start time.Time, err error, detail string, args ...any) error {
	c := check{Step: step, Name: name, OK: err == nil, Detail: fmt.Sprintf(detail, args...), Millis: time.Since(start).Milliseconds()}
	if err != nil {
		c.Detail = err.Error()
	}
	s.rep.Checks = append(s.rep.Checks, c)
	mark := "ok  "
	if !c.OK {
		mark = "FAIL"
	}
	fmt.Fprintf(s.log, "%s step %d %-28s %5dms  %s\n", mark, step, name, c.Millis, c.Detail)
	return err
}

// call invokes an MCP tool and decodes its structured result into out.
func (s *sim) call(ctx context.Context, name string, args map[string]any, out any) error {
	res, err := s.cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if res.IsError {
		var msg []string
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				msg = append(msg, t.Text)
			}
		}
		return fmt.Errorf("%s: %s", name, strings.Join(msg, "; "))
	}
	if out == nil {
		return nil
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

type evidence struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Step        int    `json:"step"`
	Title       string `json:"title"`
	DataSource  string `json:"data_source"`
	State       string `json:"state"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size_bytes"`
	URL         string `json:"url"`
}

type proof struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Sensitivity string `json:"sensitivity"`
	URL         string `json:"url"`
	Links       []struct {
		Repository string `json:"repository"`
		Number     int    `json:"pull_request_number"`
	} `json:"links"`
	Evidence []evidence `json:"evidence"`
}

type bearer struct {
	token string
	base  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func (s *sim) run(ctx context.Context, pr, commit, label string) error {
	// Step 1: discovery without a token, then a real MCP session.
	t := time.Now()
	resp, err := s.hc.Post(s.origin+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		return s.record(1, "unauthenticated /mcp", t, err, "")
	}
	resp.Body.Close()
	wa := resp.Header.Get("WWW-Authenticate")
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(wa, "resource_metadata") {
		s.record(1, "unauthenticated /mcp", t, fmt.Errorf("got HTTP %d, WWW-Authenticate %q", resp.StatusCode, wa), "")
	} else {
		s.record(1, "unauthenticated /mcp", t, nil, "HTTP 401, %s", wa)
	}
	unauth := map[string]any{"method": "POST", "url": s.origin + "/mcp", "status": resp.StatusCode,
		"request_body":     `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		"response_headers": []map[string]string{{"name": "WWW-Authenticate", "value": wa}},
		"duration_ms":      time.Since(t).Milliseconds()}

	t = time.Now()
	client := mcp.NewClient(&mcp.Implementation{Name: "prova-e2e", Version: "1"}, nil)
	s.cs, err = client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: s.origin + "/mcp", DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Timeout: 2 * time.Minute, Transport: bearer{s.token, http.DefaultTransport}}}, nil)
	if err != nil {
		return s.record(1, "connect MCP", t, err, "")
	}
	defer s.cs.Close()
	tools, err := s.cs.ListTools(ctx, nil)
	if err != nil {
		return s.record(1, "list tools", t, err, "")
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
	}
	slices.Sort(names)
	want := []string{"add_evidence", "create_proof", "get_proof", "get_upload_status", "link_pull_request", "list_proofs", "list_repositories", "set_proof_status", "start_upload", "update_proof"}
	var missing []string
	for _, w := range want {
		if !slices.Contains(names, w) {
			missing = append(missing, w)
		}
	}
	proto := ""
	if ir := s.cs.InitializeResult(); ir != nil {
		proto = ir.ProtocolVersion
	}
	if len(missing) > 0 {
		s.record(1, "list tools", t, fmt.Errorf("missing tools: %v", missing), "")
	} else {
		s.record(1, "list tools", t, nil, "protocol %s, %d tools: %s", proto, len(names), strings.Join(names, ", "))
	}

	// Step 2: create the proof.
	t = time.Now()
	var stepArgs []map[string]any
	for _, st := range steps {
		stepArgs = append(stepArgs, map[string]any{"action": strings.ReplaceAll(st.action, "<origin>", s.origin), "expected": st.expected})
	}
	args := map[string]any{
		"title":           "Simulated agent publishes a proof through MCP with every evidence kind",
		"summary":         "Generated by `cmd/e2e` in prova-observer: a simulated coding agent runs the whole Prova flow against " + s.origin + " and records what happened. All data is synthetic.",
		"preconditions":   "An agent token for the team (PROVA_TOKEN). No other setup.",
		"steps":           stepArgs,
		"expected_result": "Every step behaves as expected and a reviewer can open the proof and its evidence.",
		"environment":     map[string]any{"kind": "ci", "url": s.origin, "label": label},
	}
	if commit != "" {
		args["commit_sha"] = commit
	}
	if pr != "" {
		args["pull_requests"] = []map[string]any{prArg(pr)}
	}
	var created struct {
		Proof proof `json:"proof"`
	}
	if err := s.call(ctx, "create_proof", args, &created); err != nil {
		return s.record(2, "create_proof", t, err, "")
	}
	p := created.Proof
	s.rep.ProofID, s.rep.ProofURL = p.ID, p.URL
	var linkErr error
	if pr != "" && len(p.Links) == 0 {
		linkErr = errors.New("proof has no pull request link")
	}
	if p.Status != "draft" && linkErr == nil {
		linkErr = fmt.Errorf("status %q, want draft", p.Status)
	}
	s.record(2, "create_proof", t, linkErr, "proof %s (%s), status %s, %d link(s)", p.ID, p.URL, p.Status, len(p.Links))

	// Step 3: text evidence.
	add := func(step int, name string, a map[string]any, check func(evidence) error) {
		t := time.Now()
		a["proof_id"], a["data_source"], a["step"] = p.ID, "synthetic", step
		var out struct {
			Evidence evidence `json:"evidence"`
		}
		err := s.call(ctx, "add_evidence", a, &out)
		if err == nil && out.Evidence.State != "ready" {
			err = fmt.Errorf("evidence state %q, want ready", out.Evidence.State)
		}
		if err == nil && check != nil {
			err = check(out.Evidence)
		}
		s.record(step, name, t, err, "evidence %s (%s, %s)", out.Evidence.ID, out.Evidence.Kind, out.Evidence.State)
	}
	add(1, "add_evidence http_exchange", map[string]any{"kind": "http_exchange", "title": "MCP endpoint without a token", "http_exchange": unauth}, nil)
	add(3, "add_evidence note", map[string]any{"kind": "note", "title": "What this simulation covers",
		"text": "This proof was written by **cmd/e2e**, which plays the coding agent. Each step's *actual* field is filled from the checks it ran; the JSON report is attached to step 8."}, nil)
	add(3, "add_evidence log", map[string]any{"kind": "log", "title": "Synthetic build log",
		"text": "2026-12-07T00:00:00Z build ok\n2026-12-07T00:00:01Z tests 42 passed, 0 failed\n2026-12-07T00:00:02Z synthetic data only\n"}, nil)

	// Step 4: inline screenshot.
	pngBytes := syntheticPNG()
	pngSum := sha256.Sum256(pngBytes)
	add(4, "add_evidence screenshot", map[string]any{"kind": "screenshot", "title": "Generated test card (synthetic)",
		"content_base64": base64.StdEncoding.EncodeToString(pngBytes), "content_type": "image/png"}, func(e evidence) error {
		if e.ContentType != "image/png" {
			return fmt.Errorf("content type %q", e.ContentType)
		}
		return nil
	})

	// Step 5: resumable upload, interrupted after half.
	big := syntheticLog(10 << 20)
	bigSum := sha256.Sum256(big)
	if err := s.upload(ctx, p.ID, big); err != nil {
		s.record(5, "resumable upload", time.Now(), err, "")
	}

	// Step 7 (download checks) needs the final proof; step 6 first.
	t = time.Now()
	var status struct {
		Proof    proof    `json:"proof"`
		Warnings []string `json:"warnings"`
	}
	if err := s.call(ctx, "set_proof_status", map[string]any{"id": p.ID, "status": "passed",
		"actual_result": "See each step; filled from the simulation's checks."}, &status); err != nil {
		return s.record(6, "set_proof_status", t, err, "")
	}
	var stErr error
	if status.Proof.Status != "passed" {
		stErr = fmt.Errorf("status %q", status.Proof.Status)
	} else if status.Proof.Sensitivity != "non_production" && status.Proof.Sensitivity != "non-production" {
		stErr = fmt.Errorf("sensitivity %q, want non-production", status.Proof.Sensitivity)
	}
	s.record(6, "set_proof_status", t, stErr, "status %s, sensitivity %s, warnings %v", status.Proof.Status, status.Proof.Sensitivity, status.Warnings)

	// Step 7: read back and download.
	t = time.Now()
	var got struct {
		Proof proof `json:"proof"`
	}
	if err := s.call(ctx, "get_proof", map[string]any{"id": p.ID}, &got); err != nil {
		return s.record(7, "get_proof", t, err, "")
	}
	var notReady []string
	for _, e := range got.Proof.Evidence {
		if e.State != "ready" || e.DataSource != "synthetic" {
			notReady = append(notReady, e.ID+":"+e.State+"/"+e.DataSource)
		}
	}
	var gpErr error
	if len(got.Proof.Evidence) != 5 || len(notReady) > 0 {
		gpErr = fmt.Errorf("%d evidence items, not ready or not synthetic: %v", len(got.Proof.Evidence), notReady)
	}
	s.record(7, "get_proof", t, gpErr, "%d evidence items, all ready and synthetic", len(got.Proof.Evidence))
	for _, e := range got.Proof.Evidence {
		var want [32]byte
		switch e.Kind {
		case "screenshot":
			want = pngSum
		case "log":
			if e.Size == int64(len(big)) {
				want = bigSum
			} else {
				continue
			}
		default:
			continue
		}
		t = time.Now()
		sum, n, code, err := s.fetch(ctx, e.URL)
		if err == nil && code != http.StatusOK {
			err = fmt.Errorf("HTTP %d", code)
		}
		if err == nil && sum != want {
			err = fmt.Errorf("sha256 %x does not match the uploaded %x", sum, want)
		}
		s.record(7, "download "+e.Kind, t, err, "HTTP 200, %d bytes, sha256 %s matches", n, hex.EncodeToString(sum[:])[:16])
		if e.Kind == "screenshot" {
			t = time.Now()
			_, _, code, err := s.fetch(ctx, tamper(e.URL))
			if err == nil && code != http.StatusForbidden && code != http.StatusUnauthorized && code != http.StatusNotFound {
				err = fmt.Errorf("tampered link answered HTTP %d", code)
			}
			s.record(7, "tampered signed link", t, err, "refused with HTTP %d", code)
		}
	}

	// Step 8: list for the pull request and open the page.
	t = time.Now()
	if pr != "" {
		var list struct {
			Proofs []proof `json:"proofs"`
		}
		err := s.call(ctx, "list_proofs", listArgs(pr), &list)
		if err == nil && !slices.ContainsFunc(list.Proofs, func(q proof) bool { return q.ID == p.ID }) {
			err = fmt.Errorf("proof not in list_proofs for %s (%d proofs)", pr, len(list.Proofs))
		}
		s.record(8, "list_proofs for PR", t, err, "%d proof(s) for %s, including this one", len(list.Proofs), pr)
	}
	t = time.Now()
	resp, err = s.hc.Get(p.URL)
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
	}
	s.record(8, "proof page", t, err, "GET %s -> HTTP 200", p.URL)

	// Fill in each step's actual result and status from the checks.
	t = time.Now()
	var final []map[string]any
	for i, st := range stepArgs {
		var parts []string
		ok := true
		for _, c := range s.rep.Checks {
			if c.Step == i+1 {
				parts = append(parts, c.Name+": "+c.Detail)
				ok = ok && c.OK
			}
		}
		state := "passed"
		if !ok || len(parts) == 0 {
			state = "failed"
		}
		st["actual"], st["status"] = strings.Join(parts, "\n"), state
		final = append(final, st)
	}
	failed := slices.ContainsFunc(s.rep.Checks, func(c check) bool { return !c.OK })
	actual := fmt.Sprintf("%d checks passed.", len(s.rep.Checks))
	if failed {
		actual = "Some checks failed; see the failed steps."
	}
	if err := s.call(ctx, "update_proof", map[string]any{"id": p.ID, "steps": final, "actual_result": actual}, nil); err != nil {
		return s.record(8, "update_proof", t, err, "")
	}
	if failed {
		s.call(ctx, "set_proof_status", map[string]any{"id": p.ID, "status": "failed", "actual_result": actual}, nil)
	}
	return nil
}

func (s *sim) upload(ctx context.Context, proofID string, data []byte) error {
	t := time.Now()
	var up struct {
		Evidence    evidence `json:"evidence"`
		UploadID    string   `json:"upload_id"`
		UploadURL   string   `json:"upload_url"`
		UploadToken string   `json:"upload_token"`
	}
	if err := s.call(ctx, "start_upload", map[string]any{"proof_id": proofID, "step": 5, "kind": "log", "data_source": "synthetic",
		"title": "10 MiB synthetic log (resumable upload)", "content_type": "text/plain", "size_bytes": len(data), "filename": "synthetic.log"}, &up); err != nil {
		return err
	}
	patch := func(off, n int) (int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPatch, up.UploadURL, bytes.NewReader(data[off:off+n]))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Authorization", "Bearer "+up.UploadToken)
		req.Header.Set("Content-Type", "application/offset+octet-stream")
		req.Header.Set("Upload-Offset", strconv.Itoa(off))
		resp, err := s.hc.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	half := len(data) / 2
	if code, err := patch(0, half); err != nil || code != http.StatusNoContent {
		return fmt.Errorf("first half: HTTP %d %v", code, err)
	}
	var st struct {
		Offset int64  `json:"offset"`
		Size   int64  `json:"size_bytes"`
		State  string `json:"state"`
	}
	if err := s.call(ctx, "get_upload_status", map[string]any{"upload_id": up.UploadID}, &st); err != nil {
		return err
	}
	var err error
	if st.Offset != int64(half) || st.State != "uploading" {
		err = fmt.Errorf("after the interruption: offset %d state %s, want %d uploading", st.Offset, st.State, half)
	}
	s.record(5, "interrupted upload status", t, err, "start_upload ok; after half: offset %d of %d, state %s", st.Offset, st.Size, st.State)
	t = time.Now()
	if code, err := patch(half, len(data)-half); err != nil || code != http.StatusNoContent {
		return fmt.Errorf("resume: HTTP %d %v", code, err)
	}
	if err := s.call(ctx, "get_upload_status", map[string]any{"upload_id": up.UploadID}, &st); err != nil {
		return err
	}
	err = nil
	if st.Offset != int64(len(data)) || st.State != "ready" {
		err = fmt.Errorf("after resuming: offset %d state %s", st.Offset, st.State)
	}
	return s.record(5, "resumed upload", t, err, "offset %d of %d, state %s", st.Offset, st.Size, st.State)
}

// fetch downloads a URL without credentials and hashes the body.
func (s *sim) fetch(ctx context.Context, u string) ([32]byte, int64, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return [32]byte{}, 0, 0, err
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		return [32]byte{}, 0, 0, err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err := io.Copy(h, resp.Body)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum, n, resp.StatusCode, err
}

func tamper(u string) string {
	pu, err := url.Parse(u)
	if err != nil {
		return u
	}
	q := pu.Query()
	sig := q.Get("sig")
	if sig == "" {
		return u
	}
	flip := "0"
	if sig[len(sig)-1] == '0' {
		flip = "1"
	}
	q.Set("sig", sig[:len(sig)-1]+flip)
	pu.RawQuery = q.Encode()
	return pu.String()
}

var prRef = regexp.MustCompile(`^([\w.-]+/[\w.-]+)#(\d+)$`)

func prArg(pr string) map[string]any {
	if m := prRef.FindStringSubmatch(pr); m != nil {
		n, _ := strconv.Atoi(m[2])
		return map[string]any{"repository": m[1], "number": n}
	}
	return map[string]any{"url": pr}
}

func listArgs(pr string) map[string]any {
	a := prArg(pr)
	if u, ok := a["url"].(string); ok {
		// https://github.com/OWNER/REPO/pull/N
		parts := strings.Split(strings.TrimPrefix(u, "https://github.com/"), "/")
		if len(parts) >= 4 {
			n, _ := strconv.Atoi(parts[3])
			return map[string]any{"repository": parts[0] + "/" + parts[1], "pull_request_number": n}
		}
		return map[string]any{}
	}
	return map[string]any{"repository": a["repository"], "pull_request_number": a["number"]}
}

// syntheticPNG draws a small test card: graphite background with a green frame and tick.
func syntheticPNG() []byte {
	const w, h = 480, 270
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{0x1f, 0x23, 0x28, 0xff}
	green := color.RGBA{0x3f, 0xb9, 0x7a, 0xff}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, bg)
		}
	}
	for i := 0; i < 6; i++ {
		for x := 140; x < 340; x++ {
			img.Set(x, 60+i, green)
			img.Set(x, 210-i, green)
		}
		for y := 60; y < 210; y++ {
			img.Set(140+i, y, green)
			img.Set(340-i, y, green)
		}
	}
	for d := 0; d < 40; d++ {
		for i := 0; i < 8; i++ {
			img.Set(200+d, 135+d+i-4, green)
		}
	}
	for d := 0; d < 80; d++ {
		for i := 0; i < 8; i++ {
			img.Set(240+d, 175-d+i-4, green)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func syntheticLog(size int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "2026-12-07T00:%02d:%02dZ synthetic worker line %07d user=test-%03d ok\n", (i/60)%60, i%60, i, i%1000)
	}
	return b.Bytes()[:size]
}
