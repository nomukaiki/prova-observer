// Command prova is the Prova command-line client for CI jobs and scripts.
//
//	prova login --github-oidc          sign in with the GitHub Actions OIDC token (no secret)
//	prova whoami                       show who the token acts as
//	prova proof create --file F.json   create a proof (and its evidence) from a JSON file
//	prova upload URL FILE              send a file to an upload from start_upload / CreateUpload
//	prova init [DIR]                   add the Prova standing rule to CLAUDE.md (and AGENTS.md)
//	prova review [--lane NAME] [--watch] run a reviewer agent on proofs waiting for review
//	prova expert check DIR             check a review expert package before sharing it
//
// Environment: PROVA_URL (the deployment, e.g. https://prova.example.com), PROVA_TOKEN
// (an API token or agent token; `login` stores a CI token instead), PROVA_UPLOAD_TOKEN for
// upload.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/setup"
)

const usage = `usage:
  prova login --github-oidc
  prova whoami
  prova proof create --file proof.json
  prova upload UPLOAD_URL FILE
  prova init [DIR]
  prova review [--proof ID] [--lane NAME] [--app APP] [--watch] [--agent CMD] [--print-prompt]
  prova expert check DIR`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	var err error
	switch os.Args[1] {
	case "login":
		err = login(ctx, os.Args[2:])
	case "whoami":
		err = whoami(ctx)
	case "proof":
		if len(os.Args) < 3 || os.Args[2] != "create" {
			err = errors.New(usage)
		} else {
			err = createProof(ctx, os.Args[3:])
		}
	case "upload":
		if len(os.Args) != 4 {
			err = errors.New(usage)
		} else {
			err = upload(ctx, os.Args[2], os.Args[3], os.Getenv("PROVA_UPLOAD_TOKEN"), nil)
		}
	case "init":
		err = initRepo(os.Args[2:])
	case "review":
		// A watching reviewer runs until it is stopped, not for two hours.
		rctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err = review(rctx, os.Args[2:])
		stop()
	case "expert":
		err = expert(os.Args[2:])
	default:
		err = errors.New(usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "prova:", err)
		os.Exit(1)
	}
}

func baseURL() (string, error) {
	u := strings.TrimSuffix(os.Getenv("PROVA_URL"), "/")
	if u == "" {
		return "", errors.New("set PROVA_URL to your Prova deployment, e.g. https://prova.example.com")
	}
	return u, nil
}

func tokenFile() string {
	if d := os.Getenv("RUNNER_TEMP"); d != "" {
		return filepath.Join(d, "prova-token")
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "prova", "token")
}

func token() (string, error) {
	if t := os.Getenv("PROVA_TOKEN"); t != "" {
		return t, nil
	}
	b, err := os.ReadFile(tokenFile())
	if err != nil {
		return "", errors.New("no credentials: set PROVA_TOKEN or run `prova login --github-oidc` in GitHub Actions")
	}
	return strings.TrimSpace(string(b)), nil
}

// login fetches the job's OIDC token with audience PROVA_URL. Prova checks it against the
// team's trust policies on every request, so nothing secret is stored in the repository.
func login(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	gh := fs.Bool("github-oidc", false, "use the GitHub Actions OIDC token")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*gh {
		return errors.New("only --github-oidc is supported; elsewhere set PROVA_TOKEN to an API token")
	}
	base, err := baseURL()
	if err != nil {
		return err
	}
	reqURL, reqTok := os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"), os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN")
	if reqURL == "" || reqTok == "" {
		return errors.New("no OIDC token available: add `permissions: id-token: write` to the job")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL+"&audience="+url.QueryEscape(base), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+reqTok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var out struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Value == "" {
		return fmt.Errorf("fetching the OIDC token failed (HTTP %d)", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(tokenFile()), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(tokenFile(), []byte(out.Value), 0o600); err != nil {
		return err
	}
	return whoami(ctx)
}

type bearer struct {
	tok  string
	base http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return b.base.RoundTrip(r)
}

func clients() (*http.Client, string, error) {
	base, err := baseURL()
	if err != nil {
		return nil, "", err
	}
	tok, err := token()
	if err != nil {
		return nil, "", err
	}
	return &http.Client{Transport: bearer{tok, http.DefaultTransport}, Timeout: 5 * time.Minute}, base + "/api", nil
}

func whoami(ctx context.Context) error {
	hc, api, err := clients()
	if err != nil {
		return err
	}
	me, err := provav1connect.NewAccessServiceClient(hc, api).GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil {
		return err
	}
	fmt.Printf("%s %q in team %q (scopes: %s)\n", me.Msg.GetKind(), me.Msg.GetDisplayName(), me.Msg.GetTeamName(), strings.Join(me.Msg.GetScopes(), " "))
	return nil
}

// evidenceFile is an evidence entry in proof.json, next to the CreateProofRequest fields.
type evidenceFile struct {
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Description string `json:"description"`
	DataSource  string `json:"data_source"`
	Step        int32  `json:"step"`
	Text        string `json:"text"`
	File        string `json:"file"`
	ContentType string `json:"content_type"`
}

const inlineLimit = 8 << 20

func createProof(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("proof create", flag.ContinueOnError)
	file := fs.String("file", "", "proof JSON: CreateProofRequest fields plus an optional evidence list")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%s: %w", *file, err)
	}
	var evidence []evidenceFile
	if e, ok := doc["evidence"]; ok {
		if err := json.Unmarshal(e, &evidence); err != nil {
			return fmt.Errorf("evidence: %w", err)
		}
		delete(doc, "evidence")
	}
	rest, _ := json.Marshal(doc)
	req := &provav1.CreateProofRequest{}
	if err := protojson.Unmarshal(rest, req); err != nil {
		return fmt.Errorf("%s: %w", *file, err)
	}
	if req.CommitSha == "" {
		req.CommitSha = os.Getenv("GITHUB_SHA")
	}
	hc, api, err := clients()
	if err != nil {
		return err
	}
	proofs, ev := provav1connect.NewProofServiceClient(hc, api), provav1connect.NewEvidenceServiceClient(hc, api)
	res, err := proofs.CreateProof(ctx, connect.NewRequest(req))
	if err != nil {
		return err
	}
	p := res.Msg.GetProof()
	dir := filepath.Dir(*file)
	for i, e := range evidence {
		if err := addEvidence(ctx, ev, p.GetId(), dir, e); err != nil {
			return fmt.Errorf("evidence[%d]: %w", i, err)
		}
	}
	fmt.Println(p.GetUrl())
	return nil
}

func enumValue(m map[string]int32, prefix, v string) int32 {
	return m[prefix+strings.ToUpper(v)]
}

func addEvidence(ctx context.Context, ev provav1connect.EvidenceServiceClient, proofID, dir string, e evidenceFile) error {
	kind := provav1.EvidenceKind(enumValue(provav1.EvidenceKind_value, "EVIDENCE_KIND_", e.Kind))
	source := provav1.DataSource(enumValue(provav1.DataSource_value, "DATA_SOURCE_", e.DataSource))
	if e.File == "" {
		_, err := ev.AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{ProofId: proofID, Step: e.Step, Kind: kind, Title: e.Title, Description: e.Description, DataSource: source, Text: e.Text}))
		return err
	}
	path := e.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	ct := e.ContentType
	if ct == "" {
		ct = blob.ContentTypeFor(path)
	}
	if st.Size() <= inlineLimit {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = ev.AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{ProofId: proofID, Step: e.Step, Kind: kind, Title: e.Title, Description: e.Description, DataSource: source, Content: b, ContentType: ct}))
		return err
	}
	up, err := ev.CreateUpload(ctx, connect.NewRequest(&provav1.CreateUploadRequest{ProofId: proofID, Step: e.Step, Kind: kind, Title: e.Title, Description: e.Description, DataSource: source, ContentType: ct, SizeBytes: st.Size(), Filename: filepath.Base(path)}))
	if err != nil {
		return err
	}
	return upload(ctx, up.Msg.GetUploadUrl(), path, up.Msg.GetUploadToken(), io.Discard)
}

const chunk = 16 << 20

// upload sends a file with tus, resuming from the server's offset after interruptions.
func upload(ctx context.Context, uploadURL, path, tok string, progress io.Writer) error {
	if tok == "" {
		return errors.New("set PROVA_UPLOAD_TOKEN to the upload token")
	}
	if progress == nil {
		progress = os.Stderr
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	hc := &http.Client{Timeout: 10 * time.Minute}
	do := func(method string, body io.Reader, n int64, offset int64) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, uploadURL, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Authorization", "Bearer "+tok)
		if method == http.MethodPatch {
			req.ContentLength = n
			req.Header.Set("Content-Type", "application/offset+octet-stream")
			req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
		}
		return hc.Do(req)
	}
	failures := 0
	for {
		resp, err := do(http.MethodHead, nil, 0, 0)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("upload not found or expired (HTTP %d)", resp.StatusCode)
		}
		offset, _ := strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
		total, _ := strconv.ParseInt(resp.Header.Get("Upload-Length"), 10, 64)
		if total != st.Size() {
			return fmt.Errorf("file is %d bytes but the upload expects %d", st.Size(), total)
		}
		if offset >= total {
			fmt.Fprintf(progress, "uploaded %s (%d bytes)\n", filepath.Base(path), total)
			return nil
		}
		n := min(chunk, total-offset)
		resp, err = do(http.MethodPatch, io.NewSectionReader(f, offset, n), n, offset)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				failures = 0
				fmt.Fprintf(progress, "%d / %d bytes\n", offset+n, total)
				continue
			}
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if failures++; failures > 5 {
			return fmt.Errorf("upload failed: %w", err)
		}
		time.Sleep(time.Duration(failures) * 2 * time.Second)
	}
}

// initRepo adds the standing rule to a repository's agent instructions. It needs no
// token and changes nothing when the rule is already there.
func initRepo(args []string) error {
	dir := "."
	if len(args) > 1 {
		return errors.New(usage)
	}
	if len(args) == 1 {
		dir = args[0]
	}
	wrote, err := setup.WriteRule(dir)
	if err != nil {
		return err
	}
	if len(wrote) == 0 {
		fmt.Println("The Prova rule is already in place.")
		return nil
	}
	fmt.Println("Added the Prova rule to " + strings.Join(wrote, " and ") + ".")
	return nil
}
