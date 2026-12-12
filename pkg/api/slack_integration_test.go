package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// fakeSlack answers the Web API calls Prova makes. Code "good" installs the bot with token
// "xoxb-test"; people are known by the e-mail addresses in users (address -> Slack id).
type fakeSlack struct {
	srv     *httptest.Server
	mu      sync.Mutex
	users   map[string]string
	posts   []map[string]any
	revoked bool
}

func newFakeSlack(t *testing.T) *fakeSlack {
	t.Helper()
	f := &fakeSlack{users: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		f.mu.Lock()
		defer f.mu.Unlock()
		ok := func(v map[string]any) {
			v["ok"] = true
			_ = json.NewEncoder(w).Encode(v)
		}
		fail := func(code string) { _ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": code}) }
		method := strings.TrimPrefix(r.URL.Path, "/api/")
		if method != "oauth.v2.access" && (r.Header.Get("Authorization") != "Bearer xoxb-test" || f.revoked) {
			fail("invalid_auth")
			return
		}
		_ = r.ParseForm()
		switch method {
		case "oauth.v2.access":
			if r.Form.Get("code") != "good" || r.Form.Get("client_secret") != "slack-secret" || r.Form.Get("redirect_uri") != "http://a.test/slack/oauth" {
				fail("invalid_code")
				return
			}
			ok(map[string]any{"access_token": "xoxb-test", "token_type": "bot", "bot_user_id": "UBOT",
				"team": map[string]string{"id": "T123", "name": "Acme"}, "authed_user": map[string]string{"id": "UADMIN"}})
		case "auth.test":
			ok(map[string]any{"url": "https://acme.slack.com/"})
		case "auth.revoke":
			f.revoked = true
			ok(map[string]any{"revoked": true})
		case "conversations.list":
			ok(map[string]any{"channels": []map[string]any{
				{"id": "C1", "name": "releases"}, {"id": "G1", "name": "secret", "is_private": true, "is_member": false},
				{"id": "G2", "name": "team-qa", "is_private": true, "is_member": true},
			}})
		case "conversations.info":
			switch r.Form.Get("channel") {
			case "C1":
				ok(map[string]any{"channel": map[string]any{"id": "C1", "name": "releases"}})
			case "G1":
				ok(map[string]any{"channel": map[string]any{"id": "G1", "name": "secret", "is_private": true}})
			case "G2":
				ok(map[string]any{"channel": map[string]any{"id": "G2", "name": "team-qa", "is_private": true, "is_member": true}})
			default:
				fail("channel_not_found")
			}
		case "users.lookupByEmail":
			if id, found := f.users[r.Form.Get("email")]; found {
				ok(map[string]any{"user": map[string]any{"id": id}})
				return
			}
			fail("users_not_found")
		case "conversations.open":
			ok(map[string]any{"channel": map[string]any{"id": "D-" + r.Form.Get("users")}})
		case "chat.postMessage":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			f.posts = append(f.posts, m)
			ok(map[string]any{})
		default:
			fail("unknown_method")
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSlack) take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.posts
	f.posts = nil
	return p
}

func (e *env) personSlack(host string, p *person) provav1connect.SlackServiceClient {
	return provav1connect.NewSlackServiceClient(e.asPerson(host, p), e.srv.URL+"/api")
}

// deliver runs the Slack jobs of one event the way the worker would, at once.
func deliver(t *testing.T, e *env, w *worker.Worker, org uuid.UUID, kind string, id string) {
	t.Helper()
	ctx := context.Background()
	payload, _ := json.Marshal(store.SlackEvent{Org: org, Kind: kind, ID: uuid.MustParse(id)})
	if err := w.Handle(ctx, store.Job{Kind: store.JobSlackEvent, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PG.Exec(ctx, `DELETE FROM jobs WHERE kind = $1 AND key = $2`, store.JobSlackEvent, kind+":"+id); err != nil {
		t.Fatal(err)
	}
	rows, err := e.st.PG.Query(ctx, `DELETE FROM jobs WHERE kind = $1 AND key LIKE $2 RETURNING payload`, store.JobSlackPost, kind+":"+id+":%")
	if err != nil {
		t.Fatal(err)
	}
	var jobs []json.RawMessage
	for rows.Next() {
		var p json.RawMessage
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, p)
	}
	rows.Close()
	for _, p := range jobs {
		if err := w.Handle(ctx, store.Job{Kind: store.JobSlackPost, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
}

func channels(posts []map[string]any) map[string]string {
	out := map[string]string{}
	for _, p := range posts {
		out[p["channel"].(string)] = p["text"].(string)
	}
	return out
}

// TestSlack: a team admin connects a workspace with Add to Slack; each application has its
// own channels and people, the team's list hears about new applications, people hear only
// about apps they can see, and nothing crosses teams.
func TestSlack(t *testing.T) {
	f := newFakeSlack(t)
	app := slack.New("123.456", "slack-secret", "")
	app.WebURL, app.APIURL = f.srv.URL, f.srv.URL+"/api"
	e := setup(t, func(o *api.Options) { o.Slack = app })
	ctx := context.Background()
	admin, alice, bob := e.join(t, e.orgA, store.RoleOwner), e.join(t, e.orgA, store.RoleMember), e.join(t, e.orgA, store.RoleMember)
	adminB := e.join(t, e.orgB, store.RoleOwner)
	f.users[admin.email], f.users[alice.email], f.users[bob.email] = "UADMIN", "UALICE", "UBOB"

	// Not connected yet: the settings offer Add to Slack to admins only.
	got, err := e.personSlack("a.test", alice).GetSlackSettings(ctx, connect.NewRequest(&provav1.GetSlackSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Msg.GetAvailable() || got.Msg.GetCanConnect() || got.Msg.GetWorkspace() != nil || got.Msg.GetConnectUrl() != "http://a.test/slack/install" {
		t.Fatalf("settings before connecting: %v", got.Msg)
	}
	if res := get(t, noFollow(e.asPerson("a.test", alice)), e.srv.URL+"/slack/install"); res.StatusCode != http.StatusForbidden {
		t.Fatalf("member install = %d, want 403", res.StatusCode)
	}

	// Add to Slack: Slack's page with a signed state, then the redirect URL.
	res := get(t, noFollow(e.asPerson("a.test", admin)), e.srv.URL+"/slack/install?return=/apps/x/slack")
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || loc.Path != "/oauth/v2/authorize" || loc.Query().Get("redirect_uri") != "http://a.test/slack/oauth" ||
		!strings.Contains(loc.Query().Get("scope"), "chat:write") {
		t.Fatalf("install = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	state := loc.Query().Get("state")
	callback := func(q url.Values) *http.Response {
		return get(t, noFollow(e.http("a.test", "")), e.srv.URL+"/slack/oauth?"+q.Encode())
	}
	if res := callback(url.Values{"code": {"good"}, "state": {state + "x"}}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged state = %d", res.StatusCode)
	}
	if res := callback(url.Values{"error": {"access_denied"}, "state": {state}}); res.StatusCode != http.StatusOK {
		t.Fatalf("cancelled install = %d", res.StatusCode)
	}
	res = callback(url.Values{"code": {"good"}, "state": {state}})
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "http://a.test/apps/x/slack?slack=connected" {
		t.Fatalf("callback = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	ws, err := e.st.GetSlackWorkspace(ctx, e.orgA)
	if err != nil || ws.TeamName != "Acme" || ws.TeamURL != "https://acme.slack.com/" || strings.Contains(string(ws.BotToken), "xoxb") {
		t.Fatalf("stored workspace: %+v %v", ws, err)
	}

	// Team B is not connected and sees nothing of team A's.
	gotB, err := e.personSlack("b.test", adminB).GetSlackSettings(ctx, connect.NewRequest(&provav1.GetSlackSettingsRequest{}))
	if err != nil || gotB.Msg.GetWorkspace() != nil {
		t.Fatalf("team B settings: %v %v", gotB, err)
	}

	// Channels: public ones and private ones the bot is in.
	ch, err := e.personSlack("a.test", alice).ListSlackChannels(ctx, connect.NewRequest(&provav1.ListSlackChannelsRequest{}))
	if err != nil || len(ch.Msg.GetChannels()) != 2 {
		t.Fatalf("channels: %v %v", ch, err)
	}

	// Two apps: Web is open, Secret is restricted to Alice.
	web, err := e.personApps("a.test", alice).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Web" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	webID := web.Msg.GetApplication().GetId()
	secret, err := e.personApps("a.test", alice).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Secret" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	secretID := secret.Msg.GetApplication().GetId()

	add := func(p *person, host string, r *provav1.AddSlackSubscriptionRequest) (*provav1.SlackSubscription, error) {
		res, err := e.personSlack(host, p).AddSlackSubscription(ctx, connect.NewRequest(r))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetSubscription(), nil
	}
	c1, err := add(alice, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: webID, ChannelId: "C1"})
	if err != nil {
		t.Fatal(err)
	}
	if ev := c1.GetEvents(); len(ev) != 1 || ev[0] != "proofs" {
		t.Fatalf("default notifications: %v", ev)
	}
	// The channel hears from Prova at once, saying what will follow.
	if posts := channels(f.take()); len(posts) != 1 || !strings.Contains(posts["C1"], "new proofs in Web"+e.suffix) {
		t.Fatalf("welcome message: %v", posts)
	}
	if _, err := add(alice, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: webID, ChannelId: "C2", Events: []string{"deploys"}}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown notification: %v", err)
	}
	if _, err := add(alice, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: webID, ChannelId: "C1"}); code(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate channel: %v", err)
	}
	if _, err := add(alice, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: webID, ChannelId: "G1"}); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("private channel without the bot: %v", err)
	}
	// Slack posts to channels only: direct messages to people are not offered.
	if _, err := add(alice, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: webID, UserId: alice.id.String()}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("person subscription: %v", err)
	}
	qa, err := add(bob, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: webID, ChannelId: "G2", Events: []string{"reviews", "proofs"}})
	if err != nil {
		t.Fatal(err)
	}
	if posts := channels(f.take()); len(posts) != 1 || !strings.Contains(posts["G2"], "new proofs and reviews in Web") {
		t.Fatalf("welcome message: %v", posts)
	}
	// Nobody keeps an empty list.
	upd := func(p *person, id string, ev ...string) error {
		_, err := e.personSlack("a.test", p).UpdateSlackSubscription(ctx, connect.NewRequest(&provav1.UpdateSlackSubscriptionRequest{Id: id, Events: ev}))
		return err
	}
	if err := upd(alice, qa.GetId()); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("empty notifications: %v", err)
	}
	if err := upd(alice, c1.GetId(), "proofs", "comments"); err != nil {
		t.Fatal(err)
	}

	// Restrict Secret: Bob cannot see it, so he cannot read or change its Slack channels.
	if _, err := e.personApps("a.test", alice).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: secretID, Restricted: true})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.personSlack("a.test", bob).GetSlackSettings(ctx, connect.NewRequest(&provav1.GetSlackSettingsRequest{ApplicationId: secretID})); code(err) != connect.CodeNotFound {
		t.Fatalf("bob reads Secret's Slack settings: %v", err)
	}
	if _, err := add(bob, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: secretID, ChannelId: "C1"}); code(err) != connect.CodeNotFound {
		t.Fatalf("bob adds a channel to Secret: %v", err)
	}
	if _, err := add(alice, "a.test", &provav1.AddSlackSubscriptionRequest{ApplicationId: secretID, ChannelId: "G2"}); err != nil {
		t.Fatal(err)
	}

	// Slack is set up per application only.
	if _, err := add(admin, "a.test", &provav1.AddSlackSubscriptionRequest{ChannelId: "C1"}); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("channel without an application: %v", err)
	}
	// Settings shows every application's channels the caller can see, read-only.
	overview := func(p *person) map[string]string {
		res, err := e.personSlack("a.test", p).GetSlackSettings(ctx, connect.NewRequest(&provav1.GetSlackSettingsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.GetCanManage() {
			t.Fatal("overview is editable")
		}
		out := map[string]string{}
		for _, v := range res.Msg.GetSubscriptions() {
			if v.GetCanRemove() || v.GetApplicationId() == "" {
				t.Fatalf("overview row %v", v)
			}
			out[v.GetApplicationName()+" "+v.GetChannelName()] = strings.Join(v.GetEvents(), ",")
		}
		return out
	}
	if got := overview(bob); len(got) != 2 || got["Web"+e.suffix+" releases"] != "proofs,comments" || got["Web"+e.suffix+" team-qa"] != "proofs,reviews" {
		t.Fatalf("bob's overview: %v", got)
	}
	if got := overview(admin); len(got) != 3 || got["Secret"+e.suffix+" team-qa"] != "proofs" {
		t.Fatalf("admin's overview: %v", got)
	}
	_ = f.take()

	// Other teams cannot touch team A's subscriptions.
	if _, err := e.personSlack("b.test", adminB).RemoveSlackSubscription(ctx, connect.NewRequest(&provav1.RemoveSlackSubscriptionRequest{Id: qa.GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("team B removes: %v", err)
	}
	// A direct-message subscription left from before is neither shown nor sent to.
	if _, err := e.st.AddSlackSubscription(ctx, store.SlackSubscription{OrgID: e.orgA, AppID: uuid.MustParse(webID), UserID: alice.id, SlackUserID: "UALICE", Events: []string{"proofs"}}); err != nil {
		t.Fatal(err)
	}
	if got := overview(admin); len(got) != 3 {
		t.Fatalf("overview with an old person subscription: %v", got)
	}

	// Notifications. A new proof in Web: both its channels.
	w := worker.New(worker.Options{Store: e.st, Slack: app, PublicURL: "http://a.test"})
	pr, err := e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Checkout <works>", App: "Web" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	deliver(t, e, w, e.orgA, store.SlackEventProof, pr.Msg.GetProof().GetId())
	posts := channels(f.take())
	if len(posts) != 2 || posts["G2"] == "" || !strings.Contains(posts["C1"], "Checkout <works>") {
		t.Fatalf("proof notifications: %v", posts)
	}
	// Reviews reach #team-qa; comments reach #releases, linking to the comment.
	webProof := pr.Msg.GetProof().GetId()
	if _, err := e.personProofs("a.test", admin).ReviewProof(ctx, connect.NewRequest(&provav1.ReviewProofRequest{Id: webProof, Verdict: provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED, Note: "Looks right"})); err != nil {
		t.Fatal(err)
	}
	deliver(t, e, w, e.orgA, store.SlackEventReview, webProof)
	if posts := channels(f.take()); len(posts) != 1 || !strings.Contains(posts["G2"], "approved") {
		t.Fatalf("review notifications: %v", posts)
	}
	cm, err := e.personComments("a.test", bob).AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: webProof, Body: "Nice <b>"}))
	if err != nil {
		t.Fatal(err)
	}
	deliver(t, e, w, e.orgA, store.SlackEventComment, cm.Msg.GetComment().GetId())
	raw := f.take()
	if posts := channels(raw); len(posts) != 1 || !strings.Contains(posts["C1"], "Nice <b>") {
		t.Fatalf("comment notifications: %v", posts)
	}
	if b, _ := json.Marshal(raw); !strings.Contains(string(b), "?comment="+cm.Msg.GetComment().GetId()) {
		t.Fatalf("comment link: %s", b)
	}

	// A new proof in Secret reaches only its channel.
	pr, err = e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "Hidden", App: "Secret" + e.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	deliver(t, e, w, e.orgA, store.SlackEventProof, pr.Msg.GetProof().GetId())
	if posts := channels(f.take()); len(posts) != 1 || !strings.Contains(posts["G2"], "Hidden") {
		t.Fatalf("restricted app notifications: %v", posts)
	}

	// A new application is not announced.
	if _, err := e.proofs("a.test", alice.agent).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "First", App: "Mobile" + e.suffix})); err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := e.st.PG.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND key LIKE 'app:%'`, store.JobSlackEvent).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("new app event queued = %d %v", queued, err)
	}

	// Disconnecting is for admins; it revokes the token and removes every subscription.
	if _, err := e.personSlack("a.test", alice).DisconnectSlack(ctx, connect.NewRequest(&provav1.DisconnectSlackRequest{})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member disconnects: %v", err)
	}
	if _, err := e.personSlack("a.test", admin).DisconnectSlack(ctx, connect.NewRequest(&provav1.DisconnectSlackRequest{})); err != nil {
		t.Fatal(err)
	}
	subs, err := e.st.ListSlackSubscriptions(ctx, e.orgA, uuid.MustParse(webID))
	if err != nil || len(subs) != 0 || !f.revoked {
		t.Fatalf("after disconnect: %d subscriptions, revoked %v, %v", len(subs), f.revoked, err)
	}
}
