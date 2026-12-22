package api_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/gen/go/prova/v1/provav1connect"
	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/events"
	"github.com/nomukaiki/prova-observer/pkg/live"
	"github.com/nomukaiki/prova-observer/pkg/mcpserver"
	"github.com/nomukaiki/prova-observer/pkg/oauth"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

const evHost = "a.localhost"

// evEnv is a deployment with events: the API, the MCP server and a dispatcher that tests run
// by hand.
type evEnv struct {
	*env
	disp   *events.Dispatcher
	mcpSrv *mcpserver.Server
	mcp    *httptest.Server
	owner  *person
}

func setupEvents(t *testing.T) *evEnv {
	t.Helper()
	x := &evEnv{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	x.env = setup(t, func(o *api.Options) {
		oa, err := oauth.NewServer(oauth.Options{Issuer: "http://" + evHost, ResourcePath: "/mcp", Store: oauth.NewStore(o.Store.PG),
			Data: o.Store, SignIn: noSignIn{}, Scopes: oauth.AgentScopes, ExchangeClientID: "prova-mcp", ExchangeClientSecret: "s3cret"})
		if err != nil {
			t.Fatal(err)
		}
		o.OAuth = oa
		o.Auth.APITokens = func(ctx context.Context, tok string) (uuid.UUID, []string, error) {
			g, err := oa.LookupAPIToken(ctx, tok)
			if err != nil || g == nil {
				return uuid.Nil, nil, err
			}
			return g.AgentID, g.Scopes, nil
		}
		if x.disp, err = events.NewDispatcher(events.Options{Store: o.Store, SigningKey: o.SigningKey, PublicURL: "http://" + evHost, AllowPrivateCallbacks: true}); err != nil {
			t.Fatal(err)
		}
		o.Events = x.disp
		hub := live.NewHub(o.Store.PG, nil)
		go hub.Run(ctx)
		o.Live = hub
	})
	var err error
	if x.mcpSrv, err = mcpserver.New(mcpserver.Options{APIURL: x.srv.URL, PublicURL: "http://" + evHost, ClientSecret: "s3cret", FFmpeg: "off", DisableTeamMonitoring: true}); err != nil {
		t.Fatal(err)
	}
	x.mcp = httptest.NewServer(x.mcpSrv.Handler())
	t.Cleanup(func() { x.mcpSrv.EndEventStreams(); x.mcp.Close() })
	x.owner = x.join(t, x.orgA, store.RoleOwner)
	return x
}

func (x *evEnv) settings(p *person) provav1connect.EventServiceClient {
	return provav1connect.NewEventServiceClient(x.asPerson(evHost, p), x.srv.URL+"/api")
}

func (x *evEnv) turn(t *testing.T, on bool) {
	t.Helper()
	if _, err := x.settings(x.owner).SetEventSettings(context.Background(), connect.NewRequest(&provav1.SetEventSettingsRequest{Enabled: on})); err != nil {
		t.Fatal(err)
	}
}

func (x *evEnv) review(t *testing.T, p *person, id string, v provav1.ReviewVerdict) {
	t.Helper()
	if _, err := x.personProofs(evHost, p).ReviewProof(context.Background(), connect.NewRequest(&provav1.ReviewProofRequest{Id: id, Verdict: v, Note: "secret note"})); err != nil {
		t.Fatal(err)
	}
}

func (x *evEnv) ready(t *testing.T, token, id string) {
	t.Helper()
	if _, err := x.proofs(evHost, token).SetProofStatus(context.Background(), connect.NewRequest(&provav1.SetProofStatusRequest{Id: id, Status: provav1.ProofStatus_PROOF_STATUS_PASSED})); err != nil {
		t.Fatal(err)
	}
}

func (x *evEnv) deliver(t *testing.T) {
	t.Helper()
	if err := x.disp.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := x.disp.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type obj = map[string]any

const v2026 = "2026-07-28"

// request builds an MCP request as a client on protocol version would send it.
func (x *evEnv) request(ctx context.Context, token, version, method string, params obj) *http.Request {
	if params == nil {
		params = obj{}
	}
	if version == v2026 {
		params["_meta"] = obj{"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientInfo": obj{"name": "t", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": obj{}}
	}
	b, _ := json.Marshal(obj{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, x.mcp.URL, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if method != "initialize" {
		req.Header.Set("Mcp-Protocol-Version", version)
	}
	if version == v2026 {
		req.Header.Set("Mcp-Method", method)
		if n, ok := params["name"].(string); ok {
			req.Header.Set("Mcp-Name", n)
		}
	}
	return req
}

type rpcAnswer struct {
	Status int
	Result obj
	Error  *struct {
		Code    int
		Message string
		Data    obj
	}
}

func do(t *testing.T, req *http.Request) rpcAnswer {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	a := rpcAnswer{Status: res.StatusCode}
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatalf("HTTP %d: %s", res.StatusCode, b)
	}
	return a
}

func (x *evEnv) call(t *testing.T, token, method string, params obj) rpcAnswer {
	t.Helper()
	return do(t, x.request(context.Background(), token, v2026, method, params))
}

func (x *evEnv) must(t *testing.T, token, method string, params obj) obj {
	t.Helper()
	a := x.call(t, token, method, params)
	if a.Error != nil || a.Result["resultType"] != "complete" {
		t.Fatalf("%s %v: HTTP %d %+v %v", method, params, a.Status, a.Error, a.Result)
	}
	return a.Result
}

func (x *evEnv) wantError(t *testing.T, code int, token, method string, params obj) rpcAnswer {
	t.Helper()
	a := x.call(t, token, method, params)
	if a.Error == nil || a.Error.Code != code {
		t.Fatalf("%s %v: want error %d, got HTTP %d %+v %v", method, params, code, a.Status, a.Error, a.Result)
	}
	return a
}

// poll returns the events after cursor, and the next cursor.
func (x *evEnv) poll(t *testing.T, token, name string, args obj, cursor string) ([]obj, string) {
	t.Helper()
	r := x.must(t, token, "events/poll", obj{"name": name, "arguments": args, "cursor": cursor})
	var out []obj
	for _, e := range r["events"].([]any) {
		out = append(out, e.(obj))
	}
	return out, r["cursor"].(string)
}

func proofIDs(list []obj) []string {
	out := []string{}
	for _, e := range list {
		out = append(out, e["data"].(obj)["proof_id"].(string))
	}
	return out
}

// TestEventsSwitch: off by default, only team admins change it, agents cannot use events
// while it is off, and MCP clients are offered them only while it is on, on every protocol
// version.
func TestEventsSwitch(t *testing.T) {
	x := setupEvents(t)
	ctx := context.Background()
	member := x.join(t, x.orgA, store.RoleMember)
	got, err := x.settings(member).GetEventSettings(ctx, connect.NewRequest(&provav1.GetEventSettingsRequest{}))
	if err != nil || got.Msg.GetEnabled() || !got.Msg.GetAvailable() {
		t.Fatalf("default: %+v %v", got, err)
	}
	if _, err := x.settings(member).SetEventSettings(ctx, connect.NewRequest(&provav1.SetEventSettingsRequest{Enabled: true})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("member turns events on: %v", err)
	}
	agentAPI := provav1connect.NewEventServiceClient(x.http(evHost, x.agentA), x.srv.URL+"/api")
	if _, err := agentAPI.SetEventSettings(ctx, connect.NewRequest(&provav1.SetEventSettingsRequest{Enabled: true})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("agent turns events on: %v", err)
	}
	if _, err := agentAPI.PollEvents(ctx, connect.NewRequest(&provav1.PollEventsRequest{Selector: &provav1.EventSelector{Name: "proof.reviewed"}})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("poll while off: %v", err)
	}

	init := func(token, version string) obj {
		return do(t, x.request(ctx, token, version, "initialize", obj{"protocolVersion": version, "capabilities": obj{}, "clientInfo": obj{"name": "t", "version": "1"}})).Result
	}
	offered := func(r obj) bool {
		caps := r["capabilities"].(obj)
		ext, _ := caps["extensions"].(obj)
		_, a := caps["events"]
		_, b := ext["io.modelcontextprotocol/events"]
		if a != b {
			t.Fatalf("one of two capabilities: %v", caps)
		}
		if caps["tools"] == nil || r["instructions"] == "" {
			t.Fatalf("lost the rest: %v", r)
		}
		return a
	}
	if offered(init(x.agentA, "2025-11-25")) || offered(x.must(t, x.agentA, "server/discover", nil)) {
		t.Fatal("events offered while off")
	}
	if a := x.wantError(t, -32601, x.agentA, "events/list", nil); a.Status != http.StatusNotFound {
		t.Fatalf("status %d", a.Status)
	}
	x.turn(t, true)
	// The MCP server learns of the switch with the next token exchange: use a fresh agent.
	tok, _ := x.mintAgent(t, x.orgA, uuid.Nil, "Fresh")
	if !offered(init(tok, "2025-11-25")) || !offered(x.must(t, tok, "server/discover", nil)) {
		t.Fatal("events not offered while on")
	}
	var names []string
	for _, e := range x.must(t, tok, "events/list", nil)["events"].([]any) {
		names = append(names, e.(obj)["name"].(string))
	}
	if !slices.Equal(names, events.Names) {
		t.Fatalf("listed %v", names)
	}
	// Other methods and big bodies still reach the SDK.
	if r := x.must(t, tok, "tools/list", nil); len(r["tools"].([]any)) < 20 {
		t.Fatalf("tools: %v", r)
	}
	big := x.call(t, tok, "tools/call", obj{"name": "get_proof", "arguments": obj{"id": strings.Repeat("a", 200<<10)}})
	if big.Error == nil && big.Result["isError"] != true {
		t.Fatalf("big call: %+v", big)
	}
	// An older client without the routing headers works too.
	if a := do(t, x.request(ctx, tok, "2025-11-25", "events/poll", obj{"name": "proof.reviewed"})); a.Error != nil {
		t.Fatalf("2025-11-25: %+v", a.Error)
	}
	got, err = x.settings(member).GetEventSettings(ctx, connect.NewRequest(&provav1.GetEventSettingsRequest{}))
	if err != nil || !got.Msg.GetEnabled() || got.Msg.GetUpdatedBy() == "" {
		t.Fatalf("on: %+v %v", got, err)
	}
}

// TestEventsPoll: who gets which event, filters, cursors and bad requests.
func TestEventsPoll(t *testing.T) {
	x := setupEvents(t)
	ctx := context.Background()
	x.createProof(t, evHost, x.agentA, "acme/before"+x.suffix) // not recorded: events are off
	x.turn(t, true)
	builder, _ := x.mintAgent(t, x.orgA, x.owner.id, "Builder")
	reviewer, _ := x.mintAgent(t, x.orgA, x.owner.id, "Reviewer", "reviewer")
	_, b0 := x.poll(t, builder, "proof.reviewed", nil, "")
	web, api := "acme/web"+x.suffix, "acme/api"+x.suffix
	p1 := x.createProof(t, evHost, builder, web)
	p2 := x.createProof(t, evHost, builder, api)
	other := x.createProof(t, evHost, x.agentA, web)
	if list, _ := x.poll(t, reviewer, "proof.ready_for_review", nil, b0); len(list) != 0 {
		t.Fatalf("drafts are ready: %v", list)
	}
	x.ready(t, builder, p1.GetId())
	x.ready(t, builder, p2.GetId())
	x.ready(t, x.agentA, other.GetId())

	check := func(token, name string, args obj, want ...string) []obj {
		t.Helper()
		list, _ := x.poll(t, token, name, args, b0)
		if got := proofIDs(list); !slices.Equal(got, want) {
			t.Fatalf("%s %v: got %v, want %v", name, args, got, want)
		}
		return list
	}
	check(reviewer, "proof.ready_for_review", nil, p1.GetId(), p2.GetId(), other.GetId())
	check(reviewer, "proof.ready_for_review", obj{"repository": strings.ToUpper(web)}, p1.GetId(), other.GetId())
	check(reviewer, "proof.ready_for_review", obj{"repository": web, "pull_request_number": 1}, p1.GetId(), other.GetId())
	check(reviewer, "proof.ready_for_review", obj{"repository": web, "pull_request_number": 2})
	check(reviewer, "proof.ready_for_review", obj{"proof_id": p2.GetId()}, p2.GetId())
	check(reviewer, "proof.ready_for_review", obj{"created_by_me": true})
	check(builder, "proof.ready_for_review", nil, other.GetId()) // never what the agent did itself

	x.review(t, x.owner, p1.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_CHANGES_REQUESTED)
	x.review(t, x.owner, other.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
	list := check(builder, "proof.reviewed", nil, p1.GetId())
	check(builder, "proof.reviewed", obj{"created_by_me": false}, p1.GetId(), other.GetId())
	d := list[0]["data"].(obj)
	if d["verdict"] != "changes_requested" || d["by_kind"] != "user" || d["url"] != "http://"+evHost+"/proofs/"+p1.GetId() || d["status"] != "passed" {
		t.Fatalf("data: %v", d)
	}
	if b, _ := json.Marshal(list); strings.Contains(string(b), "secret note") || strings.Contains(string(b), x.owner.email) || strings.Contains(string(b), "Login works") {
		t.Fatalf("event carries text: %s", b)
	}

	// Comments: someone else's, on my proof.
	mine := x.agentComments(evHost, builder)
	theirs := x.personComments(evHost, x.owner)
	if _, err := mine.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: p2.GetId(), Body: "from me"})); err != nil {
		t.Fatal(err)
	}
	if _, err := theirs.AddComment(ctx, connect.NewRequest(&provav1.AddCommentRequest{ProofId: p2.GetId(), Body: "from them"})); err != nil {
		t.Fatal(err)
	}
	cl := check(builder, "comment.created", nil, p2.GetId())
	if cd := cl[0]["data"].(obj); cd["comment_id"] == nil || cd["thread_id"] != cd["comment_id"] || !strings.Contains(cd["url"].(string), "?comment=") {
		t.Fatalf("comment data: %v", cd)
	}

	// Batches: each page continues where the last ended.
	var seen []string
	cur := b0
	for range 3 {
		r := x.must(t, reviewer, "events/poll", obj{"name": "proof.ready_for_review", "cursor": cur, "maxEvents": 1})
		for _, e := range r["events"].([]any) {
			seen = append(seen, e.(obj)["data"].(obj)["proof_id"].(string))
		}
		if more := len(seen) < 3; r["hasMore"] != more {
			t.Fatalf("hasMore = %v after %d", r["hasMore"], len(seen))
		}
		cur = r["cursor"].(string)
	}
	if !slices.Equal(seen, []string{p1.GetId(), p2.GetId(), other.GetId()}) {
		t.Fatalf("pages: %v", seen)
	}

	// A deleted proof is no longer reported.
	if _, err := x.personProofs(evHost, x.owner).DeleteProof(ctx, connect.NewRequest(&provav1.DeleteProofRequest{Id: p2.GetId()})); err != nil {
		t.Fatal(err)
	}
	check(reviewer, "proof.ready_for_review", nil, p1.GetId(), other.GetId())

	// Lost history is reported as truncated, not hidden.
	if _, err := x.st.PG.Exec(ctx, `UPDATE proof_events SET created_at = now() - interval '8 days' WHERE org_id = $1`, x.orgA); err != nil {
		t.Fatal(err)
	}
	if r := x.must(t, reviewer, "events/poll", obj{"name": "proof.ready_for_review", "cursor": b0, "maxAgeMs": 60000}); r["truncated"] != true || len(r["events"].([]any)) != 0 {
		t.Fatalf("maxAgeMs: %v", r)
	}
	if err := x.st.CleanupEvents(ctx); err != nil {
		t.Fatal(err)
	}
	if r := x.must(t, reviewer, "events/poll", obj{"name": "proof.ready_for_review", "cursor": b0}); r["truncated"] != true || len(r["events"].([]any)) != 0 {
		t.Fatalf("after cleanup: %v", r)
	}

	// Bad requests.
	if a := x.wantError(t, -32023, builder, "events/poll", obj{"name": "nope"}); a.Error.Data["kind"] != "event" {
		t.Fatalf("%+v", a.Error)
	}
	for _, args := range []obj{{"repo": "x"}, {"app": ""}, {"app": "no such app"}, {"repository": "x"}, {"pull_request_number": 1}, {"proof_id": "x"},
		{"proof_id": uuid.NewString()}, {"created_by_me": "yes"}} {
		x.wantError(t, -32602, builder, "events/poll", obj{"name": "proof.reviewed", "arguments": args})
	}
	x.wantError(t, -32602, builder, "events/poll", obj{"name": "proof.reviewed", "cursor": "zzz"})
	for _, h := range []string{"Mcp-Name", "Mcp-Method"} {
		req := x.request(ctx, builder, v2026, "events/poll", obj{"name": "proof.reviewed"})
		req.Header.Set(h, "other")
		if a := do(t, req); a.Error == nil || a.Error.Code != -32020 || a.Status != http.StatusBadRequest {
			t.Fatalf("%s mismatch: %+v", h, a)
		}
	}
	req := x.request(ctx, builder, v2026, "events/poll", obj{"name": "proof.reviewed"})
	req.Header.Set("Mcp-Name", "=?base64?"+base64.StdEncoding.EncodeToString([]byte("proof.reviewed"))+"?=")
	if a := do(t, req); a.Error != nil {
		t.Fatalf("base64 name: %+v", a.Error)
	}
}

// TestEventsAccess: events follow the team and the app access of the agent's sponsor.
func TestEventsAccess(t *testing.T) {
	x := setupEvents(t)
	ctx := context.Background()
	x.turn(t, true)
	member := x.join(t, x.orgA, store.RoleMember)
	agent, _ := x.mintAgent(t, x.orgA, member.id, "Member's", "builder", "reviewer")
	_, c0 := x.poll(t, agent, "proof.ready_for_review", nil, "")
	created, err := x.personApps(evHost, x.owner).CreateApplication(ctx, connect.NewRequest(&provav1.CreateApplicationRequest{Name: "Secret " + x.suffix}))
	if err != nil {
		t.Fatal(err)
	}
	app := created.Msg.GetApplication()
	if _, err := x.personApps(evHost, x.owner).SetApplicationAccess(ctx, connect.NewRequest(&provav1.SetApplicationAccessRequest{Id: app.GetId(), Restricted: true})); err != nil {
		t.Fatal(err)
	}
	res, err := x.proofs(evHost, x.agentA).CreateProof(ctx, connect.NewRequest(&provav1.CreateProofRequest{Title: "x", App: app.GetName()}))
	if err != nil {
		t.Fatal(err)
	}
	x.ready(t, x.agentA, res.Msg.GetProof().GetId())
	if list, _ := x.poll(t, agent, "proof.ready_for_review", nil, c0); len(list) != 0 {
		t.Fatalf("event about a restricted app: %v", list)
	}
	x.wantError(t, -32602, agent, "events/poll", obj{"name": "proof.ready_for_review", "arguments": obj{"app": app.GetName()}})
	x.wantError(t, -32602, agent, "events/poll", obj{"name": "proof.ready_for_review", "arguments": obj{"proof_id": res.Msg.GetProof().GetId()}})
	if list, _ := x.poll(t, x.owner.agent, "proof.ready_for_review", obj{"app": app.GetId()}, c0); len(list) != 1 {
		t.Fatalf("admin's agent: %v", list)
	}

	// Another team records and reads its own events only.
	bc := provav1connect.NewEventServiceClient(x.http("b.test", x.agentB), x.srv.URL+"/api")
	if _, err := bc.PollEvents(ctx, connect.NewRequest(&provav1.PollEventsRequest{Selector: &provav1.EventSelector{Name: "proof.ready_for_review"}, Cursor: c0})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("other team, events off: %v", err)
	}
	if err := x.st.SetEventsEnabled(ctx, x.orgB, uuid.Nil, true); err != nil {
		t.Fatal(err)
	}
	r, err := bc.PollEvents(ctx, connect.NewRequest(&provav1.PollEventsRequest{Selector: &provav1.EventSelector{Name: "proof.ready_for_review"}, Cursor: c0}))
	if err != nil || len(r.Msg.GetEvents()) != 0 {
		t.Fatalf("other team: %+v %v", r, err)
	}
}

// TestEventsOrder: concurrent changes never slip behind a cursor that was already given out.
func TestEventsOrder(t *testing.T) {
	x := setupEvents(t)
	x.turn(t, true)
	reviewer, _ := x.mintAgent(t, x.orgA, x.owner.id, "Reviewer", "reviewer")
	_, cur := x.poll(t, reviewer, "proof.ready_for_review", nil, "")
	const n = 40
	var ids []string
	for range n {
		ids = append(ids, x.createProof(t, evHost, x.agentA, "acme/web"+x.suffix).GetId())
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { x.ready(t, x.agentA, id) })
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	seen := map[string]int{}
	for last := false; ; {
		var list []obj
		list, cur = x.poll(t, reviewer, "proof.ready_for_review", nil, cur)
		for _, id := range proofIDs(list) {
			seen[id]++
		}
		if last && len(list) == 0 {
			break
		}
		select {
		case <-done:
			last = true
		default:
		}
	}
	for _, id := range ids {
		if seen[id] != 1 {
			t.Errorf("proof %s seen %d times", id, seen[id])
		}
	}
}

// --- stream ---

type evStream struct {
	msgs   chan obj
	cancel context.CancelFunc
}

func (x *evEnv) stream(t *testing.T, token string, params obj) *evStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	res, err := http.DefaultClient.Do(x.request(ctx, token, v2026, "events/stream", params))
	if err != nil {
		t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("stream: %d %s %s", res.StatusCode, ct, b)
	}
	s := &evStream{msgs: make(chan obj, 64), cancel: cancel}
	go func() {
		defer res.Body.Close()
		defer close(s.msgs)
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var m obj
				_ = json.Unmarshal([]byte(d), &m)
				s.msgs <- m
			}
		}
	}()
	return s
}

func (s *evStream) want(t *testing.T, method string, within time.Duration) obj {
	t.Helper()
	select {
	case m, ok := <-s.msgs:
		if !ok {
			t.Fatalf("stream ended, want %s", method)
		}
		if method == "" {
			if m["result"] == nil || m["id"] != 7.0 {
				t.Fatalf("got %v, want the final result", m)
			}
			return m
		}
		p, _ := m["params"].(obj)
		meta, _ := p["_meta"].(obj)
		if m["method"] == "notifications/events/heartbeat" && method != "heartbeat" {
			return s.want(t, method, within)
		}
		if m["method"] != "notifications/events/"+method || meta["io.modelcontextprotocol/subscriptionId"] != 7.0 {
			t.Fatalf("got %v, want %s", m, method)
		}
		return p
	case <-time.After(within):
		t.Fatalf("no %s within %s", method, within)
	}
	return nil
}

// TestEventsStream: events arrive as they happen, with heartbeats between them; the stream
// resumes from a cursor, and ends when events are turned off or the server stops.
func TestEventsStream(t *testing.T) {
	x := setupEvents(t)
	x.turn(t, true)
	builder, _ := x.mintAgent(t, x.orgA, x.owner.id, "Builder")
	p := x.createProof(t, evHost, builder, "acme/web"+x.suffix)
	s := x.stream(t, builder, obj{"name": "proof.reviewed", "arguments": obj{"proof_id": p.GetId()}, "heartbeatMs": 1})
	act := s.want(t, "active", 5*time.Second)
	if act["heartbeatMs"] != 5000.0 || act["truncated"] != false {
		t.Fatalf("active: %v", act)
	}
	x.ready(t, builder, p.GetId())
	hb := s.want(t, "heartbeat", 7*time.Second)
	if hb["cursor"] == "" || hb["cursor"] == act["cursor"] {
		t.Fatalf("the heartbeat did not move the cursor: %v after %v", hb, act)
	}
	start := time.Now()
	x.review(t, x.owner, p.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_REJECTED)
	ev := s.want(t, "event", 5*time.Second)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("event took %s", took)
	}
	if ev["name"] != "proof.reviewed" || ev["data"].(obj)["verdict"] != "rejected" || ev["eventId"] == "" {
		t.Fatalf("event: %v", ev)
	}
	// A reconnecting client gets the same event, with the same id, from its last cursor.
	again := x.stream(t, builder, obj{"name": "proof.reviewed", "arguments": obj{"proof_id": p.GetId()}, "cursor": act["cursor"]})
	if a := again.want(t, "active", 5*time.Second); a["cursor"] != act["cursor"] {
		t.Fatalf("resumed at %v, want %v", a["cursor"], act["cursor"])
	}
	if e2 := again.want(t, "event", 5*time.Second); e2["eventId"] != ev["eventId"] || e2["cursor"] != ev["cursor"] {
		t.Fatalf("replayed %v, want %v", e2, ev)
	}
	again.cancel()

	x.turn(t, false)
	term := s.want(t, "terminated", 7*time.Second)
	if term["error"].(obj)["code"] != -32024.0 {
		t.Fatalf("terminated: %v", term)
	}
	s.want(t, "", time.Second)

	x.turn(t, true)
	s = x.stream(t, builder, obj{"name": "comment.created"})
	s.want(t, "active", 5*time.Second)
	x.mcpSrv.EndEventStreams()
	s.want(t, "", 2*time.Second)
	a := do(t, x.request(context.Background(), builder, v2026, "events/stream", obj{"name": "nope"}))
	if a.Error == nil || a.Error.Code != -32023 {
		t.Fatalf("invalid stream: %+v", a)
	}
}

// --- webhooks ---

const secretA, secretB = "whsec_MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=", "whsec_YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXphYmNkZWY="

type hook struct {
	id, sub, sigs string
	ts            string
	raw           []byte
	body          obj
}

func (h hook) signedBy(secret string) bool {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "%s.%s.%s", h.id, h.ts, h.raw)
	return slices.Contains(strings.Fields(h.sigs), "v1,"+base64.StdEncoding.EncodeToString(m.Sum(nil)))
}

type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	got    []hook
	status int    // answer to events
	echo   string // answer to a verification instead of the challenge
	checks int
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{status: 200}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		b, _ := io.ReadAll(req.Body)
		h := hook{id: req.Header.Get("webhook-id"), ts: req.Header.Get("webhook-timestamp"), sigs: req.Header.Get("webhook-signature"), sub: req.Header.Get("X-MCP-Subscription-Id"), raw: b}
		_ = json.Unmarshal(b, &h.body)
		if h.body["type"] == "verification" {
			r.checks++
			c := h.body["challenge"]
			if r.echo != "" {
				c = r.echo
			}
			_ = json.NewEncoder(w).Encode(obj{"challenge": c})
			return
		}
		r.got = append(r.got, h)
		if r.status == 302 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *receiver) take() []hook {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.got
	r.got = nil
	return out
}

func (r *receiver) answer(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = status
}

func hookTo(url, secret, name string, args obj) obj {
	return obj{"name": name, "arguments": args, "delivery": obj{"mode": "webhook", "url": url, "secret": secret}}
}

// TestEventsWebhook: verification, signed delivery, refresh with a new secret, retries,
// refusals, unsubscribing and the end of access.
func TestEventsWebhook(t *testing.T) {
	x := setupEvents(t)
	ctx := context.Background()
	x.turn(t, true)
	builder, agent := x.mintAgent(t, x.orgA, x.owner.id, "Builder")
	recv := newReceiver(t)
	url := recv.URL + "/cb"
	review := func() string {
		t.Helper()
		p := x.createProof(t, evHost, builder, "acme/web"+x.suffix)
		x.ready(t, builder, p.GetId())
		x.review(t, x.owner, p.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
		return p.GetId()
	}
	due := func() {
		t.Helper()
		if _, err := x.st.PG.Exec(ctx, `UPDATE event_deliveries SET run_at = now() WHERE subscription_id IN (SELECT id FROM event_subscriptions WHERE org_id = $1)`, x.orgA); err != nil {
			t.Fatal(err)
		}
	}

	// Refusals.
	for _, bad := range []obj{hookTo("ftp://x", secretA, "proof.reviewed", nil), hookTo("http://u:p@x/", secretA, "proof.reviewed", nil), hookTo(url, "short", "proof.reviewed", nil), hookTo("", secretA, "proof.reviewed", nil)} {
		x.wantError(t, -32602, builder, "events/subscribe", bad)
	}
	if a := x.wantError(t, -32026, builder, "events/subscribe", obj{"name": "proof.reviewed", "delivery": obj{"mode": "push"}}); a.Error.Data["feature"] != "deliveryMode" {
		t.Fatalf("%+v", a.Error)
	}
	recv.echo = "wrong"
	if a := x.wantError(t, -32027, builder, "events/subscribe", hookTo(url, secretA, "proof.reviewed", nil)); a.Error.Data["reason"] != "challenge_failed" {
		t.Fatalf("%+v", a.Error)
	}
	if a := x.wantError(t, -32027, builder, "events/subscribe", hookTo("http://127.0.0.1:1/", secretA, "proof.reviewed", nil)); a.Error.Data["reason"] != "connection_refused" {
		t.Fatalf("%+v", a.Error)
	}
	recv.echo, recv.checks = "", 0

	params := hookTo(url, secretA, "proof.reviewed", nil)
	params["ttlMs"] = 1
	sub := x.must(t, builder, "events/subscribe", params)
	id := sub["id"].(string)
	until, _ := time.Parse(time.RFC3339, sub["refreshBefore"].(string))
	if left := time.Until(until); left < 4*time.Minute || left > 6*time.Minute || sub["deliveryStatus"] != nil {
		t.Fatalf("subscribed: %v", sub)
	}
	p1 := review()
	x.deliver(t)
	got := recv.take()
	if len(got) != 1 || got[0].body["data"].(obj)["proof_id"] != p1 || got[0].sub != id || got[0].id != got[0].body["eventId"] || got[0].body["cursor"] == nil || !got[0].signedBy(secretA) || got[0].signedBy(secretB) {
		t.Fatalf("delivered: %+v", got)
	}

	// Refresh with a new secret: same subscription, no new check, both secrets sign for a while.
	params = hookTo(url, secretB, "proof.reviewed", nil)
	params["ttlMs"] = nil
	sub = x.must(t, builder, "events/subscribe", params)
	until, _ = time.Parse(time.RFC3339, sub["refreshBefore"].(string))
	if left := time.Until(until); sub["id"] != id || left < 23*time.Hour || left > 25*time.Hour || recv.checks != 1 || sub["deliveryStatus"].(obj)["lastDeliveryAt"] == nil {
		t.Fatalf("refreshed: %v, %d checks", sub, recv.checks)
	}
	review()
	x.deliver(t)
	if got = recv.take(); len(got) != 1 || !got[0].signedBy(secretA) || !got[0].signedBy(secretB) {
		t.Fatalf("after rotation: %+v", got)
	}

	// A failed delivery is retried with the same id and does not hold back the next; the
	// cursor stays before it.
	recv.answer(500)
	review()
	x.deliver(t)
	first := recv.take()
	recv.answer(200)
	p4 := review()
	x.deliver(t)
	second := recv.take()
	if len(first) != 1 || len(second) != 1 || second[0].body["data"].(obj)["proof_id"] != p4 {
		t.Fatalf("around a failure: %+v %+v", first, second)
	}
	due()
	x.deliver(t)
	retry := recv.take()
	if len(retry) != 1 || retry[0].id != first[0].id || retry[0].body["cursor"] == second[0].body["cursor"] {
		t.Fatalf("retry: %+v", retry)
	}
	// 410 and redirects: not followed; 410 is not tried again.
	recv.answer(302)
	review()
	x.deliver(t)
	recv.answer(410)
	due()
	x.deliver(t)
	due()
	x.deliver(t)
	if got = recv.take(); len(got) != 2 {
		t.Fatalf("redirect then gone: %d requests", len(got))
	}

	// Lasting failures suspend delivery until the next refresh.
	recv.answer(200)
	if _, err := x.st.PG.Exec(ctx, `UPDATE event_subscriptions SET failures = 9, failed_since = now() - interval '2 hours' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	recv.answer(503)
	review()
	x.deliver(t)
	recv.answer(200)
	due()
	x.deliver(t)
	if got = recv.take(); len(got) != 1 {
		t.Fatalf("suspended yet called %d times", len(got))
	}
	sub = x.must(t, builder, "events/subscribe", params)
	if st := sub["deliveryStatus"].(obj); st["active"] != false || st["lastError"] != "http_5xx" {
		t.Fatalf("status of a suspended subscription: %v", st)
	}
	x.deliver(t)
	if got = recv.take(); len(got) != 1 {
		t.Fatalf("resumed: %d", len(got))
	}

	// Unsubscribe is final and idempotent.
	x.must(t, builder, "events/unsubscribe", obj{"name": "proof.reviewed", "arguments": nil, "delivery": obj{"url": url}})
	x.must(t, builder, "events/unsubscribe", obj{"name": "proof.reviewed", "delivery": obj{"url": url}})
	review()
	x.deliver(t)
	if got = recv.take(); len(got) != 0 {
		t.Fatalf("after unsubscribing: %+v", got)
	}

	// Limits.
	for i := range 50 {
		x.must(t, builder, "events/subscribe", hookTo(url, secretA, "proof.reviewed", obj{"repository": fmt.Sprintf("acme/r%d", i)}))
	}
	if a := x.wantError(t, -32025, builder, "events/subscribe", hookTo(url, secretA, "proof.reviewed", nil)); a.Error.Data["limit"] != "subscriptions" {
		t.Fatalf("%+v", a.Error)
	}
	if _, err := x.st.PG.Exec(ctx, `DELETE FROM event_subscriptions WHERE agent_id = $1`, agent.ID); err != nil {
		t.Fatal(err)
	}
}

// TestEventsWebhookEnds: whatever takes the agent's access away stops deliveries at once and
// tells the subscriber.
func TestEventsWebhookEnds(t *testing.T) {
	x := setupEvents(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := x.st.PG.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for name, end := range map[string]func(agent store.Agent, sponsor *person){
		"events off":    func(store.Agent, *person) { x.turn(t, false) },
		"agent revoked": func(a store.Agent, _ *person) { exec(`UPDATE agents SET revoked_at = now() WHERE id = $1`, a.ID) },
		"token rotated": func(a store.Agent, _ *person) {
			exec(`UPDATE agents SET token_public_id = $2 WHERE id = $1`, a.ID, uuid.NewString()[:16])
		},
		"sponsor leaves": func(_ store.Agent, p *person) { exec(`DELETE FROM memberships WHERE user_id = $1`, p.id) },
	} {
		t.Run(name, func(t *testing.T) {
			x.turn(t, true)
			sponsor := x.join(t, x.orgA, store.RoleMember)
			tok, a := x.mintAgent(t, x.orgA, sponsor.id, "Builder")
			recv := newReceiver(t)
			// Two proofs' worth of waiting: one queued before access ends, one event after.
			x.must(t, tok, "events/subscribe", hookTo(recv.URL, secretA, "proof.reviewed", nil))
			p := x.createProof(t, evHost, tok, "acme/web"+x.suffix)
			x.ready(t, tok, p.GetId())
			x.review(t, x.owner, p.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
			if _, err := x.st.QueueEventDeliveries(ctx, 200); err != nil {
				t.Fatal(err)
			}
			end(a, sponsor)
			if err := x.disp.Flush(ctx); err != nil { // before the sweep notices
				t.Fatal(err)
			}
			if got := recv.take(); len(got) != 0 {
				t.Fatalf("delivered after access ended: %+v", got)
			}
			x.deliver(t)
			got := recv.take()
			if len(got) != 1 || got[0].body["type"] != "terminated" || !got[0].signedBy(secretA) {
				t.Fatalf("want one terminated notice, got %+v", got)
			}
		})
	}

	// Losing an app or the proof: silent, and the subscription goes on.
	x.turn(t, true)
	recv := newReceiver(t)
	rev, _ := x.mintAgent(t, x.orgA, x.join(t, x.orgA, store.RoleMember).id, "Reviewer", "reviewer")
	x.must(t, rev, "events/subscribe", hookTo(recv.URL, secretA, "proof.ready_for_review", nil))
	p := x.createProof(t, evHost, x.agentA, "acme/web"+x.suffix)
	x.ready(t, x.agentA, p.GetId())
	if _, err := x.st.QueueEventDeliveries(ctx, 200); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE proofs SET deleted_at = now() WHERE id = $1`, p.GetId())
	x.deliver(t)
	if got := recv.take(); len(got) != 0 {
		t.Fatalf("event about a deleted proof: %+v", got)
	}
}

// TestEventsWebhookPaused: while the roles of the agent's sponsor are unconfirmed (ADR 0053),
// events wait, queued or not; the subscription goes on, and a sign-in delivers them.
func TestEventsWebhookPaused(t *testing.T) {
	x := setupEvents(t)
	ctx := context.Background()
	x.turn(t, true)
	sponsor := x.join(t, x.orgA, store.RoleMember)
	tok, _ := x.mintAgent(t, x.orgA, sponsor.id, "Builder")
	recv := newReceiver(t)
	x.must(t, tok, "events/subscribe", hookTo(recv.URL, secretA, "proof.reviewed", nil))
	reviewed := func() string {
		t.Helper()
		p := x.createProof(t, evHost, tok, "acme/web"+x.suffix)
		x.ready(t, tok, p.GetId())
		x.review(t, x.owner, p.GetId(), provav1.ReviewVerdict_REVIEW_VERDICT_APPROVED)
		return p.GetId()
	}
	confirmed := func(ago string) {
		t.Helper()
		if _, err := x.st.PG.Exec(ctx, `UPDATE memberships SET roles_confirmed_at = now() - $2::interval WHERE user_id = $1`, sponsor.id, ago); err != nil {
			t.Fatal(err)
		}
	}
	queued := reviewed()
	if _, err := x.st.QueueEventDeliveries(ctx, 200); err != nil {
		t.Fatal(err)
	}
	waiting := reviewed()
	recv.take() // the verification

	confirmed("61 minutes")
	x.st.RolesMaxAge = time.Hour
	t.Cleanup(func() { x.st.RolesMaxAge = 0 })
	x.deliver(t)
	if got := recv.take(); len(got) != 0 {
		t.Fatalf("sent while paused: %+v", got)
	}
	if n, err := x.st.QueueEventDeliveries(ctx, 200); err != nil || n != 0 {
		t.Fatalf("a paused subscription keeps the dispatcher busy: %d %v", n, err)
	}
	if ids, _, err := x.st.DueEventSubscriptions(ctx, 200); err != nil || len(ids) != 0 {
		t.Fatalf("a paused subscription is due: %v %v", ids, err)
	}

	confirmed("0 minutes")
	x.deliver(t)
	got := recv.take()
	if len(got) != 2 {
		t.Fatalf("want both events after the pause, got %+v", got)
	}
	for i, id := range []string{queued, waiting} {
		if b, _ := json.Marshal(got[i].body); !strings.Contains(string(b), id) {
			t.Errorf("event %d is not about proof %s: %s", i, id, b)
		}
	}
}
