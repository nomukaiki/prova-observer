package api_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/tokens"
)

// fakeGitHub answers the GitHub calls of the install flow. Code "code-<login>" signs in as
// login; installation inst belongs to "acme", and only acme's people can see it.
func fakeGitHub(t *testing.T, inst int64, repo string) *httptest.Server {
	t.Helper()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/app":
			_ = json.NewEncoder(w).Encode(map[string]string{"html_url": "http://" + r.Host + "/apps/prova-test"})
		case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("client_secret") != "shh" || !strings.HasPrefix(r.Form.Get("code"), "code-") {
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "user-" + strings.TrimPrefix(r.Form.Get("code"), "code-")})
		case r.Method == http.MethodGet && r.URL.Path == "/user/installations":
			var list []map[string]any
			if auth == "user-acme" {
				list = append(list, map[string]any{"id": inst, "account": map[string]string{"login": "acme"}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(list), "installations": list})
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/"+strconv.FormatInt(inst, 10)+"/access_tokens":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "inst-tok", "expires_at": time.Now().Add(time.Hour)})
		case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories" && auth == "inst-tok":
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": []map[string]any{{"id": 9001, "full_name": repo, "default_branch": "trunk"}}})
		default:
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(gh.Close)
	return gh
}

func newTestApp(t *testing.T, ghURL string) *github.App {
	t.Helper()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := github.NewApp(42, string(pemKey), "hook-secret")
	if err != nil {
		t.Fatal(err)
	}
	app.APIURL, app.WebURL, app.ClientID, app.ClientSecret = ghURL, ghURL, "Iv1.test", "shh"
	return app
}

func noFollow(c *http.Client) *http.Client {
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func get(t *testing.T, c *http.Client, u string) *http.Response {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

// TestGitHubInstallButton: a team admin's Install on GitHub carries a signed state naming
// their team; the callback links the installation only when the person's own GitHub account
// can see it, never to a team other than the one it is linked to, and never from a forged
// state.
func TestGitHubInstallButton(t *testing.T) {
	repo := "acme/private-" + uuid.NewString()[:8]
	inst := time.Now().UnixNano() % 1e12
	id := strconv.FormatInt(inst, 10)
	gh := fakeGitHub(t, inst, repo)
	app := newTestApp(t, gh.URL)
	e := setup(t, func(o *api.Options) {
		o.GitHub = app
		o.InstallationOrg = func(context.Context, *http.Request, int64, string) (uuid.UUID, error) {
			return uuid.Nil, store.ErrNotFound // like a distribution: only the button links
		}
	})
	ctx := context.Background()
	adminA, memberA, adminB := e.join(t, e.orgA, store.RoleOwner), e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgB, store.RoleOwner)

	// A member who is not an admin cannot start the install; nobody signed in is sent to sign in.
	if res := get(t, noFollow(e.asPerson("a.test", memberA)), e.srv.URL+"/github/install"); res.StatusCode != http.StatusForbidden {
		t.Fatalf("member install = %d, want 403", res.StatusCode)
	}
	if res := get(t, noFollow(e.http("a.test", "")), e.srv.URL+"/github/install"); res.StatusCode != http.StatusFound || !strings.HasPrefix(res.Header.Get("Location"), "/auth/login") {
		t.Fatalf("anonymous install = %d %q", res.StatusCode, res.Header.Get("Location"))
	}

	start := func(host string, p *person, query string) string {
		res := get(t, noFollow(e.asPerson(host, p)), e.srv.URL+"/github/install"+query)
		loc, _ := url.Parse(res.Header.Get("Location"))
		if res.StatusCode != http.StatusFound || loc.Path != "/apps/prova-test/installations/new" || loc.Query().Get("state") == "" {
			t.Fatalf("install = %d %q", res.StatusCode, res.Header.Get("Location"))
		}
		return loc.Query().Get("state")
	}
	stateA, stateB := start("a.test", adminA, ""), start("b.test", adminB, "")
	// The callback can arrive on any host (a distribution's account host).
	callback := func(q url.Values) *http.Response {
		return get(t, noFollow(e.http("account.test", "")), e.srv.URL+"/github/setup?"+q.Encode())
	}

	// A forged or altered state is refused.
	if res := callback(url.Values{"installation_id": {id}, "setup_action": {"install"}, "code": {"code-acme"}, "state": {stateA + "x"}}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged state = %d", res.StatusCode)
	}
	// Someone whose GitHub account cannot see the installation cannot claim it for team B.
	if res := callback(url.Values{"installation_id": {id}, "setup_action": {"install"}, "code": {"code-mallory"}, "state": {stateB}}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign installation = %d, want 403", res.StatusCode)
	}
	if _, err := e.st.InstallationOrg(ctx, inst); err == nil {
		t.Fatal("installation linked without proof of access")
	}

	// The installer: linked to team A with its repositories, back on team A's Applications page.
	res := callback(url.Values{"installation_id": {id}, "setup_action": {"install"}, "code": {"code-acme"}, "state": {stateA}})
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "http://a.test/?github=connected" {
		t.Fatalf("install callback = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if org, err := e.st.InstallationOrg(ctx, inst); err != nil || org != e.orgA {
		t.Fatalf("installation org = %v, %v", org, err)
	}
	repos, err := e.st.ListRepositories(ctx, e.orgA)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range repos {
		if r.FullName() == repo {
			found = r.InstallationID == inst && r.Connection == "github_app" && r.DefaultBranch == "trunk"
		}
	}
	if !found {
		t.Fatalf("repository %s not connected in team A: %+v", repo, repos)
	}
	if b, _ := e.st.ListRepositories(ctx, e.orgB); len(b) != 0 {
		t.Fatalf("team B got repositories: %+v", b)
	}

	// The same installation cannot be moved to team B by someone who is not an admin of
	// team A, even if they can see it.
	if res := callback(url.Values{"installation_id": {id}, "setup_action": {"install"}, "code": {"code-acme"}, "state": {stateB}}); res.StatusCode != http.StatusConflict {
		t.Fatalf("other team = %d, want 409", res.StatusCode)
	}

	// A change of repositories comes back without a code: Prova asks GitHub for one and
	// keeps the installation in a new state.
	// It returns to the page it started from, on the team's origin only.
	stateDetail := start("a.test", adminA, "?return=/apps/123")
	res = callback(url.Values{"installation_id": {id}, "setup_action": {"update"}, "state": {stateDetail}})
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || loc.Path != "/login/oauth/authorize" || loc.Query().Get("client_id") != "Iv1.test" {
		t.Fatalf("update without code = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res = callback(url.Values{"code": {"code-acme"}, "state": {loc.Query().Get("state")}})
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "http://a.test/apps/123?github=connected" {
		t.Fatalf("after authorize = %d %q", res.StatusCode, res.Header.Get("Location"))
	}

	evil := start("a.test", adminA, "?return="+url.QueryEscape("//evil.example/x"))
	if res := callback(url.Values{"installation_id": {id}, "code": {"code-acme"}, "state": {evil}}); res.Header.Get("Location") != "http://a.test/?github=connected" {
		t.Fatalf("foreign return = %q", res.Header.Get("Location"))
	}

	// Settings > GitHub lists the team's installation with its repositories.
	gha, err := provav1connect.NewRepositoryServiceClient(e.asPerson("a.test", memberA), e.srv.URL+"/api").GetGitHubApp(ctx, connect.NewRequest(&provav1.GetGitHubAppRequest{}))
	if err != nil || gha.Msg.GetInstallUrl() != "http://a.test/github/install" || len(gha.Msg.GetInstallations()) != 1 ||
		gha.Msg.GetInstallations()[0].GetAccountLogin() != "acme" || gha.Msg.GetInstallations()[0].GetRepositoryCount() != 1 ||
		gha.Msg.GetWebhookUrl() != "" || gha.Msg.GetLastWebhookTime() != nil { // the hosting service runs the App (ADR 0048)
		t.Fatalf("github app = %v, %v", gha, err)
	}
	if gb, err := provav1connect.NewRepositoryServiceClient(e.asPerson("b.test", adminB), e.srv.URL+"/api").GetGitHubApp(ctx, connect.NewRequest(&provav1.GetGitHubAppRequest{})); err != nil || len(gb.Msg.GetInstallations()) != 0 {
		t.Fatalf("team B github app = %v, %v", gb, err)
	}
	// Settings > GitHub is a place to come back to.
	settings := start("a.test", adminA, "?return=/settings/github")
	if res := callback(url.Values{"installation_id": {id}, "code": {"code-acme"}, "state": {settings}}); res.Header.Get("Location") != "http://a.test/settings/github?github=connected" {
		t.Fatalf("settings return = %q", res.Header.Get("Location"))
	}

	// A member of team A who is an admin of team B cannot take it to team B: the page names
	// team A. Once they are an admin of both teams, installing from team B moves it there.
	inB := func() *person {
		if _, err := e.st.AddMember(ctx, e.orgB, memberA.id, store.RoleOwner); err != nil {
			t.Fatal(err)
		}
		q := *memberA
		q.cookie, q.csrf = uuid.NewString(), uuid.NewString()
		if err := e.st.CreateSession(ctx, tokens.Hash(q.cookie), store.Session{UserID: q.id, OrgID: e.orgB, CSRF: q.csrf}, time.Hour); err != nil {
			t.Fatal(err)
		}
		return &q
	}()
	stateBoth := start("b.test", inB, "")
	if res := callback(url.Values{"installation_id": {id}, "code": {"code-acme"}, "state": {stateBoth}}); res.StatusCode != http.StatusConflict {
		t.Fatalf("member of A = %d, want 409", res.StatusCode)
	}
	if org, _ := e.st.InstallationOrg(ctx, inst); org != e.orgA {
		t.Fatal("installation moved by a member")
	}
	if err := e.st.SetMemberRole(ctx, e.orgA, memberA.id, store.RoleOwner); err != nil {
		t.Fatal(err)
	}
	res = callback(url.Values{"installation_id": {id}, "code": {"code-acme"}, "state": {stateBoth}})
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "http://b.test/?github=connected" {
		t.Fatalf("move = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if org, err := e.st.InstallationOrg(ctx, inst); err != nil || org != e.orgB {
		t.Fatalf("installation org after move = %v, %v", org, err)
	}
	for _, check := range []struct {
		org  uuid.UUID
		want int64
	}{{e.orgA, 0}, {e.orgB, inst}} {
		rs, _ := e.st.ListRepositories(ctx, check.org)
		for _, r := range rs {
			if r.FullName() == repo && r.InstallationID != check.want {
				t.Fatalf("repository in %v: installation %d, want %d", check.org, r.InstallationID, check.want)
			}
		}
	}

	// The Applications page's button points at /github/install on the team's own origin.
	list := e.personApps("b.test", adminB)
	if u := listInstallURL(t, list); u != "http://b.test/github/install" {
		t.Fatalf("install url = %q", u)
	}
}

// TestWebhookLeavesUnclaimedInstallations: with an InstallationOrg hook that answers
// ErrNotFound, an installation webhook is accepted and links nothing.
func TestWebhookLeavesUnclaimedInstallations(t *testing.T) {
	gh := fakeGitHub(t, 1, "acme/x")
	app := newTestApp(t, gh.URL)
	e := setup(t, func(o *api.Options) {
		o.GitHub = app
		o.InstallationOrg = func(context.Context, *http.Request, int64, string) (uuid.UUID, error) {
			return uuid.Nil, store.ErrNotFound
		}
	})
	inst := time.Now().UnixNano() % 1e9
	body, _ := json.Marshal(map[string]any{"action": "created", "installation": map[string]any{"id": inst, "account": map[string]string{"login": "evil"}},
		"repositories": []map[string]any{{"id": 1, "full_name": "evil/repo"}}})
	m := hmac.New(sha256.New, []byte("hook-secret"))
	m.Write(body)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/github/webhook", bytes.NewReader(body))
	req.Header.Set("X-GitHub-Event", "installation")
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
	res, err := e.http("a.test", "").Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("webhook = %d", res.StatusCode)
	}
	if _, err := e.st.InstallationOrg(context.Background(), inst); err == nil {
		t.Fatal("webhook linked an unclaimed installation")
	}
}

func listInstallURL(t *testing.T, c provav1connect.ApplicationServiceClient) string {
	t.Helper()
	res, err := c.ListApplications(context.Background(), connect.NewRequest(&provav1.ListApplicationsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetGithubAppInstallUrl()
}
