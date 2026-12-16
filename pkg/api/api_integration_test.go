package api_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/blob"
	"github.com/nomukaiki/prova-observer/pkg/migrations"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// env is a deployment serving two teams by host (a.test and b.test), like a distribution.
type env struct {
	srv          *httptest.Server
	st           *store.Store
	blobs        blob.Store
	orgA, orgB   uuid.UUID
	agentA       string
	agentB       string
	tokenOnlyWeb string // API token limited to acme/web
	suffix       string
}

func setup(t *testing.T, opts ...func(*api.Options)) *env {
	t.Helper()
	url := os.Getenv("PROVA_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("PROVA_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	pg, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	if err := migrations.Postgres(ctx, pg, t.Logf); err != nil {
		t.Fatal(err)
	}
	st := store.New(pg)
	e := &env{st: st, suffix: strings.ReplaceAll(uuid.NewString()[:8], "-", "")}
	for _, o := range []*uuid.UUID{&e.orgA, &e.orgB} {
		*o = uuid.New()
		if _, err := pg.Exec(ctx, `INSERT INTO organizations (id, name, slug) VALUES ($1, $2, $3)`, *o, "Team "+o.String()[:6], "t"+strings.ReplaceAll(o.String()[:13], "-", "")); err != nil {
			t.Fatal(err)
		}
	}
	mint := func(org uuid.UUID, name string) string {
		tok, _ := tokens.New(tokens.Agent)
		if _, err := st.CreateTokenAgent(ctx, org, uuid.Nil, name, tok.PublicID, tok.SecretHash); err != nil {
			t.Fatal(err)
		}
		return tok.String()
	}
	e.agentA, e.agentB = mint(e.orgA, "Agent A"), mint(e.orgB, "Agent B")
	apiTok, _ := tokens.New(tokens.API)
	if _, err := st.CreateAPIToken(ctx, store.APIToken{OrgID: e.orgA, Name: "web only", PublicID: apiTok.PublicID, SecretHash: apiTok.SecretHash,
		Scopes: auth.AgentScopes, Repositories: []string{"acme/web" + e.suffix}, ExpiresAt: farFuture()}, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	e.tokenOnlyWeb = apiTok.String()

	orgOf := func(r *http.Request) (uuid.UUID, error) {
		if strings.HasPrefix(r.Host, "b.test") {
			return e.orgB, nil
		}
		return e.orgA, nil
	}
	blobs, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.blobs = blobs
	// Sign-in happens elsewhere (like prova-cloud); tests create sessions directly.
	sessions, err := auth.NewSessions(ctx, auth.SessionsOptions{
		Store: st, PublicURL: "http://a.test", OrgID: orgOf,
		SignInURL: func(*http.Request, string) string { return "http://account.test/" },
	})
	if err != nil {
		t.Fatal(err)
	}
	o := api.Options{
		Store: st, Blob: blobs, PublicURL: "http://a.test", ResolveOrganization: orgOf,
		PublicURLFor: func(r *http.Request) string { return "http://" + r.Host },
		SigningKey:   bytes.Repeat([]byte("k"), 32),
		Auth:         &auth.Authenticator{Store: st, OrgID: orgOf, Sessions: sessions},
		StorageQuota: func(_ context.Context, org uuid.UUID) (api.StorageQuota, error) {
			if org == e.orgA {
				return api.StorageQuota{LimitBytes: 5 << 30, Label: "Test plan", UsedBytes: 2400, Detail: "Shared by 2 teams"}, nil
			}
			return api.StorageQuota{}, nil
		},
	}
	for _, f := range opts {
		f(&o)
	}
	h, err := api.NewHandler(o)
	if err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(h)
	t.Cleanup(e.srv.Close)
	return e
}

type hostTransport struct{ host, token string }

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = h.host
	if h.token != "" {
		r.Header.Set("Authorization", "Bearer "+h.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (e *env) http(host, token string) *http.Client {
	return &http.Client{Transport: hostTransport{host, token}}
}

func (e *env) proofs(host, token string) provav1connect.ProofServiceClient {
	return provav1connect.NewProofServiceClient(e.http(host, token), e.srv.URL+"/api")
}

func (e *env) evidence(host, token string) provav1connect.EvidenceServiceClient {
	return provav1connect.NewEvidenceServiceClient(e.http(host, token), e.srv.URL+"/api")
}

func code(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return 0
}

func (e *env) createProof(t *testing.T, host, token, repo string) *provav1.Proof {
	t.Helper()
	res, err := e.proofs(host, token).CreateProof(context.Background(), connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Login works", Steps: []*provav1.ProofStep{{Action: "Sign in"}},
		Links: []*provav1.PullRequestRef{{Repository: repo, Number: 1}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetProof()
}

// TestTeamIsolation: another team's proofs are not_found, and tokens only work for their team.
func TestTeamIsolation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	if p.GetAuthor().GetKind() != provav1.AuthorKind_AUTHOR_KIND_AGENT || p.GetUrl() != "http://a.test/proofs/"+p.GetId() {
		t.Fatalf("author/url: %+v %s", p.GetAuthor(), p.GetUrl())
	}
	_, err := e.proofs("b.test", e.agentB).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
	if code(err) != connect.CodeNotFound {
		t.Fatalf("team B reading team A's proof: %v", err)
	}
	list, err := e.proofs("b.test", e.agentB).ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range list.Msg.GetProofs() {
		if q.GetId() == p.GetId() {
			t.Fatal("team B lists team A's proof")
		}
	}
	for _, try := range []func() error{
		func() error {
			_, err := e.proofs("b.test", e.agentB).SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: p.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_FAILED}))
			return err
		},
		func() error {
			_, err := e.proofs("b.test", e.agentB).DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p.GetId()}))
			return err
		},
		func() error {
			_, err := e.evidence("b.test", e.agentB).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{ProofId: p.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_NOTE, Text: "x"}))
			return err
		},
	} {
		if err := try(); code(err) != connect.CodeNotFound {
			t.Fatalf("team B writing team A's proof: %v", err)
		}
	}
	_, err = e.proofs("b.test", e.agentA).ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{}))
	if code(err) != connect.CodeUnauthenticated {
		t.Fatalf("team A's token on team B: %v", err)
	}
}

// TestScopes: agents cannot manage the team; unauthenticated calls are rejected.
func TestScopes(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	acc := provav1connect.NewAccessServiceClient(e.http("a.test", e.agentA), e.srv.URL+"/api")
	if _, err := acc.CreateAgent(ctx, connect.NewRequest(&provav1.CreateAgentRequest{Name: "sneaky"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent creating an agent: %v", err)
	}
	if _, err := acc.GetSetupPrompt(ctx, connect.NewRequest(&provav1.GetSetupPromptRequest{Client: "codex"})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent reading the setup prompt: %v", err)
	}
	if _, err := acc.ListApiTokens(ctx, connect.NewRequest(&provav1.ListApiTokensRequest{})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent listing tokens: %v", err)
	}
	me, err := acc.GetMe(ctx, connect.NewRequest(&provav1.GetMeRequest{}))
	if err != nil || me.Msg.GetKind() != "agent" || me.Msg.GetMcpUrl() != "http://a.test/mcp" {
		t.Fatalf("GetMe: %+v %v", me, err)
	}
	if _, err := e.proofs("a.test", "").ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{})); code(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous: %v", err)
	}
}

// TestRepositoryLimitedToken: an API token limited to a repository cannot touch others.
func TestRepositoryLimitedToken(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	other := e.createProof(t, "a.test", e.agentA, "acme/api"+e.suffix)
	_, err := e.proofs("a.test", e.tokenOnlyWeb).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "x", Links: []*provav1.PullRequestRef{{Repository: "acme/api" + e.suffix, Number: 2}},
	}))
	if code(err) != connect.CodePermissionDenied {
		t.Fatalf("linking another repository: %v", err)
	}
	if _, err := e.proofs("a.test", e.tokenOnlyWeb).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unlinked proof from a limited token: %v", err)
	}
	if _, err := e.proofs("a.test", e.tokenOnlyWeb).SetProofStatus(ctx, connect.NewRequest(&provav1.SetProofStatusRequest{Id: other.GetId(), Status: provav1.ProofStatus_PROOF_STATUS_PASSED})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("changing a proof of another repository: %v", err)
	}
	mine := e.createProof(t, "a.test", e.tokenOnlyWeb, "acme/web"+e.suffix)
	if mine.GetAuthor().GetKind() != provav1.AuthorKind_AUTHOR_KIND_TOKEN {
		t.Fatalf("author kind %v", mine.GetAuthor().GetKind())
	}
}

// TestResumableUpload: tus upload in two requests, then a ranged download by signed link.
func TestResumableUpload(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	content := []byte("0123456789abcdefghij")
	up, err := e.evidence("a.test", e.agentA).CreateUpload(ctx, connect.NewRequest(&provav1.CreateUploadRequest{
		ProofId: p.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_VIDEO, DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC,
		Filename: "run.mp4", SizeBytes: int64(len(content)), Step: 1,
	}))
	if err != nil {
		t.Fatal(err)
	}
	m := up.Msg
	if m.GetEvidence().GetState() != provav1.EvidenceState_EVIDENCE_STATE_UPLOADING || m.GetEvidence().GetContentType() != "video/mp4" {
		t.Fatalf("evidence %+v", m.GetEvidence())
	}
	uploadPath := strings.TrimPrefix(m.GetUploadUrl(), "http://a.test")
	tus := func(method string, offset string, body []byte, token string) *http.Response {
		req, _ := http.NewRequest(method, e.srv.URL+uploadPath, bytes.NewReader(body))
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Authorization", "Bearer "+token)
		if method == http.MethodPatch {
			req.Header.Set("Content-Type", "application/offset+octet-stream")
			req.Header.Set("Upload-Offset", offset)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if r := tus(http.MethodHead, "", nil, e.agentA); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("agent token on tus: %d", r.StatusCode)
	}
	if r := tus(http.MethodPatch, "0", content[:8], m.GetUploadToken()); r.StatusCode != http.StatusNoContent || r.Header.Get("Upload-Offset") != "8" {
		t.Fatalf("first part: %d %s", r.StatusCode, r.Header.Get("Upload-Offset"))
	}
	if r := tus(http.MethodPatch, "0", content[:8], m.GetUploadToken()); r.StatusCode != http.StatusConflict {
		t.Fatalf("stale offset: %d", r.StatusCode)
	}
	if r := tus(http.MethodHead, "", nil, m.GetUploadToken()); r.Header.Get("Upload-Offset") != "8" || r.Header.Get("Upload-Length") != "20" {
		t.Fatalf("HEAD: %v", r.Header)
	}
	if r := tus(http.MethodPatch, "8", content[8:], m.GetUploadToken()); r.StatusCode != http.StatusNoContent {
		t.Fatalf("last part: %d", r.StatusCode)
	}
	ev, err := e.evidence("a.test", e.agentA).GetEvidence(ctx, connect.NewRequest(&provav1.GetEvidenceRequest{Id: m.GetEvidence().GetId()}))
	if err != nil {
		t.Fatal(err)
	}
	got := ev.Msg.GetEvidence()
	if got.GetState() != provav1.EvidenceState_EVIDENCE_STATE_READY || got.GetSizeBytes() != 20 || got.GetUrl() == "" {
		t.Fatalf("after upload: %+v", got)
	}
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+strings.TrimPrefix(got.GetUrl(), "http://a.test"), nil)
	req.Header.Set("Range", "bytes=10-14")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(b) != "abcde" || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("range: %d %q %s", resp.StatusCode, b, resp.Header.Get("Content-Type"))
	}
	resp, _ = http.Get(e.srv.URL + strings.TrimPrefix(got.GetUrl(), "http://a.test") + "0")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("tampered link: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// TestActiveContentDownloadsAsAttachment: uploaded HTML is never rendered on Prova's origin.
func TestActiveContentDownloadsAsAttachment(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	res, err := e.evidence("a.test", e.agentA).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
		ProofId: p.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_FILE, Content: []byte("<script>alert(1)</script>"), ContentType: "text/html",
	}))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(e.srv.URL + strings.TrimPrefix(res.Msg.GetEvidence().GetUrl(), "http://a.test"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("headers: %v", resp.Header)
	}
	got, err := e.proofs("a.test", e.agentA).GetProof(ctx, connect.NewRequest(&provav1.GetProofRequest{Id: p.GetId()}))
	if err != nil || got.Msg.GetProof().GetSensitivity() != provav1.Sensitivity_SENSITIVITY_POSSIBLY_SENSITIVE {
		t.Fatalf("unflagged evidence must make the proof possibly sensitive: %v", err)
	}
}

// TestProofApp: the app label is trimmed, filters lists case-insensitively, is counted by
// ListApps and stays within the team.
func TestProofApp(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	repo := "acme/mono" + e.suffix
	a := e.proofs("a.test", e.agentA)
	res, err := a.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{
		Title: "Web login", App: "  web ", Links: []*provav1.PullRequestRef{{Repository: repo, Number: 1}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	web := res.Msg.GetProof()
	if web.GetApp() != "web" {
		t.Fatalf("app = %q", web.GetApp())
	}
	api := e.createProof(t, "a.test", e.agentA, repo)
	if _, err := a.UpdateProof(ctx, connect.NewRequest(&provav1.UpdateProofRequest{Id: api.GetId(), App: "api"})); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", App: "two\nlines"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("multi-line app: %v", err)
	}
	list, err := a.ListProofs(ctx, connect.NewRequest(&provav1.ListProofsRequest{Repository: repo, App: "WEB"}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(list.Msg.GetProofs()); n != 1 || list.Msg.GetProofs()[0].GetId() != web.GetId() {
		t.Fatalf("filter by app: %d proofs", n)
	}
	apps, err := a.ListApps(ctx, connect.NewRequest(&provav1.ListAppsRequest{Repository: repo}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range apps.Msg.GetApps() {
		got = append(got, fmt.Sprintf("%s:%d", x.GetName(), x.GetProofCount()))
	}
	if strings.Join(got, ",") != "api:1,web:1" {
		t.Fatalf("apps = %v", got)
	}
	other, err := e.proofs("b.test", e.agentB).ListApps(ctx, connect.NewRequest(&provav1.ListAppsRequest{Repository: repo}))
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Msg.GetApps()) != 0 {
		t.Fatalf("team B sees team A's apps: %v", other.Msg.GetApps())
	}
}

// TestEmbedLinks: only synthetic screenshots and videos get embed URLs; they serve without
// credentials, reject a wrong signature and stop working when the evidence is deleted.
func TestEmbedLinks(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 64))
	add := func(src provav1.DataSource, kind provav1.EvidenceKind, ct string, body []byte) *provav1.Evidence {
		t.Helper()
		res, err := e.evidence("a.test", e.agentA).AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
			ProofId: p.GetId(), Kind: kind, DataSource: src, Content: body, ContentType: ct,
		}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetEvidence()
	}
	synthetic := add(provav1.DataSource_DATA_SOURCE_SYNTHETIC, provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, "image/png", png)
	production := add(provav1.DataSource_DATA_SOURCE_PRODUCTION, provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, "image/png", png)
	file := add(provav1.DataSource_DATA_SOURCE_SYNTHETIC, provav1.EvidenceKind_EVIDENCE_KIND_FILE, "application/pdf", []byte("%PDF-1.4"))
	if production.GetEmbedUrl() != "" || file.GetEmbedUrl() != "" {
		t.Fatalf("only synthetic screenshots and videos embed: %q %q", production.GetEmbedUrl(), file.GetEmbedUrl())
	}
	u := synthetic.GetEmbedUrl()
	if !strings.HasPrefix(u, "http://a.test/embed/"+synthetic.GetId()+"/") || !strings.HasSuffix(u, ".png") {
		t.Fatalf("embed url %q", u)
	}
	get := func(path string) *http.Response {
		t.Helper()
		resp, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	path := strings.TrimPrefix(u, "http://a.test")
	if resp := get(path); resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(resp.Header.Get("Cache-Control"), "public") {
		t.Fatalf("embed: %d %v", resp.StatusCode, resp.Header)
	}
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+path, nil)
	req.Host = "b.test"
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("another team's origin must not serve it: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
	if resp := get(strings.Replace(path, "/embed/"+synthetic.GetId()+"/", "/embed/"+synthetic.GetId()+"/0", 1)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong signature: %d", resp.StatusCode)
	}
	if resp := get("/embed/" + production.GetId() + "/" + path[strings.LastIndex(path, "/")+1:]); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("another item's signature: %d", resp.StatusCode)
	}
	if _, err := e.evidence("a.test", e.agentA).DeleteEvidence(ctx, connect.NewRequest(&provav1.DeleteEvidenceRequest{Id: synthetic.GetId()})); err != nil {
		t.Fatal(err)
	}
	if resp := get(path); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted evidence still served: %d", resp.StatusCode)
	}
}

// TestStorageFullKeepsAgentsWorking: past the limit, evidence is accepted but not kept, and
// an upload's bytes are read and discarded (ADR 0043).
func TestStorageFullKeepsAgentsWorking(t *testing.T) {
	var asked []int64
	e := setup(t, func(o *api.Options) {
		o.StorageFull = func(_ context.Context, _ uuid.UUID, n int64) (bool, error) {
			asked = append(asked, n)
			return true, nil
		}
	})
	ctx := context.Background()
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	ev := e.evidence("a.test", e.agentA)
	shot, err := ev.AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
		ProofId: p.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_SCREENSHOT, Title: "Home",
		DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC, Content: []byte("\x89PNG\r\n\x1a\n0000"), ContentType: "image/png",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if g := shot.Msg.GetEvidence(); g.GetState() != provav1.EvidenceState_EVIDENCE_STATE_NOT_STORED || g.GetUrl() != "" || g.GetSizeBytes() != 0 {
		t.Fatalf("screenshot %+v", g)
	}
	note, err := ev.AddEvidence(ctx, connect.NewRequest(&provav1.AddEvidenceRequest{
		ProofId: p.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_NOTE, Text: "hello",
	}))
	if err != nil || note.Msg.GetEvidence().GetText() != "" || note.Msg.GetEvidence().GetState() != provav1.EvidenceState_EVIDENCE_STATE_NOT_STORED {
		t.Fatalf("note: %v %+v", err, note)
	}
	content := []byte("0123456789")
	up, err := ev.CreateUpload(ctx, connect.NewRequest(&provav1.CreateUploadRequest{
		ProofId: p.GetId(), Kind: provav1.EvidenceKind_EVIDENCE_KIND_VIDEO, DataSource: provav1.DataSource_DATA_SOURCE_SYNTHETIC,
		Filename: "run.mp4", SizeBytes: int64(len(content)),
	}))
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPatch, e.srv.URL+strings.TrimPrefix(up.Msg.GetUploadUrl(), "http://a.test"), bytes.NewReader(content))
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set("Authorization", "Bearer "+up.Msg.GetUploadToken())
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	req.Header.Set("Upload-Offset", "0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Upload-Offset") != "10" {
		t.Fatalf("patch: %d %s", resp.StatusCode, resp.Header.Get("Upload-Offset"))
	}
	st, err := ev.GetUpload(ctx, connect.NewRequest(&provav1.GetUploadRequest{UploadId: up.Msg.GetUploadId()}))
	if err != nil || st.Msg.GetState() != provav1.EvidenceState_EVIDENCE_STATE_NOT_STORED || st.Msg.GetOffset() != 10 {
		t.Fatalf("upload: %v %+v", err, st)
	}
	if n, err := e.st.TeamStorageBytes(ctx, e.orgA); err != nil || n != 0 {
		t.Fatalf("team storage %d %v", n, err)
	}
	if len(asked) != 3 || asked[2] != 10 {
		t.Fatalf("hook asked %v", asked)
	}
}
