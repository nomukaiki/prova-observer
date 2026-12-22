package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
)

// The MCP events extension (io.modelcontextprotocol/events, SEP-3415, ADR 0051): events/list,
// poll, stream, subscribe and unsubscribe. The SDK has no support for it and cannot stream
// from custom methods, so these methods are answered here, in front of the SDK's handler and
// behind the same bearer check. They are offered only to agents of teams that turned events
// on; for everyone else they are unknown methods.

const (
	eventsExtension   = "io.modelcontextprotocol/events"
	metaSubscription  = "io.modelcontextprotocol/subscriptionId"
	metaVersion       = "io.modelcontextprotocol/protocolVersion"
	routingVersion    = "2026-07-28" // from here on requests carry Mcp-Method and Mcp-Name
	maxEventsRequest  = 64 << 10
	maxAgentStreams   = 50
	defaultHeartbeat  = 25 * time.Second // also the longest wait of one PollEvents
	minHeartbeat      = 5 * time.Second
	nextPoll          = 15 * time.Second
	streamWriteWithin = 15 * time.Second

	// callbackErrorHeader carries the category of a callback failure (api.CallbackErrorHeader).
	callbackErrorHeader = "Prova-Callback-Error"
)

// JSON-RPC error codes, the extension's among them.
const (
	codeInvalidParams     = -32602
	codeInternal          = -32603
	codeHeaderMismatch    = -32020
	codeNotFound          = -32023
	codeForbidden         = -32024
	codeResourceExhausted = -32025
	codeUnsupported       = -32026
	codeCallback          = -32027
)

const eventInstructions = `Events: this server supports the MCP events extension. When your client can subscribe to events, subscribe to proof.reviewed (with proof_id) after set_proof_status instead of calling wait_for_review again and again, to comment.created to answer reviewers, and as a reviewer to proof.ready_for_review. An event only says what happened and where: read the proof with get_proof and comments with list_comments before you act.`

type rpcError struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return e.Message }

func badParams(format string, a ...any) *rpcError {
	return &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf(format, a...)}
}

// eventError turns an API error into the extension's.
func eventError(err error) *rpcError {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return &rpcError{Code: codeInternal, Message: "Prova could not be reached; try again"}
	}
	why := map[string]any{"reason": ce.Message()}
	switch ce.Code() {
	case connect.CodeInvalidArgument, connect.CodeNotFound: // not found: the app or proof of a filter
		return badParams("%s", ce.Message())
	case connect.CodePermissionDenied, connect.CodeUnauthenticated:
		return &rpcError{Code: codeForbidden, Message: "Forbidden", Data: why}
	case connect.CodeResourceExhausted:
		return &rpcError{Code: codeResourceExhausted, Message: ce.Message(), Data: map[string]any{"limit": "subscriptions"}}
	case connect.CodeFailedPrecondition:
		if r := ce.Meta().Get(callbackErrorHeader); r != "" {
			return &rpcError{Code: codeCallback, Message: ce.Message(), Data: map[string]any{"reason": r}}
		}
	}
	return &rpcError{Code: codeInternal, Message: "Prova could not handle the request; try again"}
}

// --- capabilities ---

// advertiseEvents adds the extension to what initialize and server/discover answer. ChatGPT
// reads a top-level "events" capability instead, which the SDK's type cannot hold.
func advertiseEvents(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		switch r := res.(type) {
		case *mcp.InitializeResult:
			return &initializeWithEvents{r}, nil
		case *mcp.DiscoverResult:
			return &discoverWithEvents{r}, nil
		}
		return res, nil
	}
}

type initializeWithEvents struct{ *mcp.InitializeResult }

func (r *initializeWithEvents) MarshalJSON() ([]byte, error) { return addEvents(r.InitializeResult) }

type discoverWithEvents struct{ *mcp.DiscoverResult }

func (r *discoverWithEvents) MarshalJSON() ([]byte, error) { return addEvents(r.DiscoverResult) }

func addEvents(result any) ([]byte, error) {
	b, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	var m, caps, ext map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(m["capabilities"], &caps)
	if caps == nil {
		caps = map[string]json.RawMessage{}
	}
	_ = json.Unmarshal(caps["extensions"], &ext)
	if ext == nil {
		ext = map[string]json.RawMessage{}
	}
	ext[eventsExtension] = json.RawMessage(`{}`)
	caps["events"] = json.RawMessage(`{}`)
	if caps["extensions"], err = json.Marshal(ext); err != nil {
		return nil, err
	}
	if m["capabilities"], err = json.Marshal(caps); err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

// --- catalog ---

func object(props map[string]any, more map[string]any) map[string]any {
	o := map[string]any{"type": "object", "properties": props}
	for k, v := range more {
		o[k] = v
	}
	return o
}

func text(desc string, enum ...string) map[string]any {
	p := map[string]any{"type": "string", "description": desc}
	if len(enum) > 0 {
		p["enum"] = enum
	}
	return p
}

type eventType struct {
	Name          string         `json:"name"`
	Title         string         `json:"title"`
	Description   string         `json:"description"`
	Delivery      []string       `json:"delivery"`
	InputSchema   map[string]any `json:"inputSchema"`
	PayloadSchema map[string]any `json:"payloadSchema"`
}

func newEventType(name, title, desc string, mine bool, payload map[string]any) eventType {
	data := map[string]any{
		"proof_id":    text("The proof; read it with get_proof."),
		"url":         text("The proof's page."),
		"status":      text("The proof's status when the event was sent.", "draft", "passed", "failed", "blocked"),
		"application": text("The proof's application, when it has one."),
		"pull_requests": map[string]any{"type": "array", "description": "The pull requests the proof is linked to.",
			"items": object(map[string]any{"repository": text("OWNER/REPO"), "number": map[string]any{"type": "integer"}}, nil)},
		"by_kind": text("Who caused it.", "user", "agent", "ci", "token"),
	}
	for k, v := range payload {
		data[k] = v
	}
	return eventType{Name: name, Title: title, Description: desc, Delivery: []string{"push", "poll", "webhook"},
		InputSchema: object(map[string]any{
			"app":                 text("Only proofs of this application (its id or name)."),
			"repository":          text("Only proofs linked to this repository, as OWNER/REPO."),
			"pull_request_number": map[string]any{"type": "integer", "minimum": 1, "description": "With repository: only proofs linked to this pull request."},
			"proof_id":            text("Only this proof."),
			"created_by_me":       map[string]any{"type": "boolean", "default": mine, "description": "Only proofs this MCP client created."},
		}, map[string]any{"additionalProperties": false, "dependentRequired": map[string]any{"pull_request_number": []string{"repository"}}}),
		PayloadSchema: object(data, map[string]any{"required": []string{"proof_id", "url", "status", "pull_requests", "by_kind"}})}
}

var eventTypes = []eventType{
	newEventType("proof.reviewed", "Proof reviewed", "A proof got its verdict: approved, changes requested or rejected.", true,
		map[string]any{"verdict": text("The verdict; get_proof has the note.", "approved", "changes_requested", "rejected")}),
	newEventType("proof.ready_for_review", "Proof ready for review", "A proof left draft and waits for a review.", false, nil),
	newEventType("comment.created", "New comment", "Someone commented on a proof or replied to a comment.", true,
		map[string]any{"comment_id": text("The comment; read it with list_comments."), "thread_id": text("The thread the comment belongs to."),
			"severity": text("The severity a reviewer gave it, if any.", "blocker", "major", "minor")}),
}

// --- requests ---

type eventParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Cursor    *string         `json:"cursor"`
	MaxAgeMs  *int64          `json:"maxAgeMs"`

	MaxEvents   *int32 `json:"maxEvents"`
	HeartbeatMs *int64 `json:"heartbeatMs"`

	Delivery struct {
		Mode   string `json:"mode"`
		URL    string `json:"url"`
		Secret string `json:"secret"`
	} `json:"delivery"`
	TTLMs json.RawMessage `json:"ttlMs"`

	Meta map[string]any `json:"_meta"`
}

func (p *eventParams) cursor() string {
	if p.Cursor == nil {
		return ""
	}
	return *p.Cursor
}

func (p *eventParams) maxAge() int64 {
	if p.MaxAgeMs == nil {
		return 0
	}
	return *p.MaxAgeMs
}

func (p *eventParams) selector() (*provav1.EventSelector, *rpcError) {
	if !slices.ContainsFunc(eventTypes, func(t eventType) bool { return t.Name == p.Name }) {
		return nil, &rpcError{Code: codeNotFound, Message: "NotFound", Data: map[string]any{"kind": "event", "name": p.Name}}
	}
	if p.MaxAgeMs != nil && *p.MaxAgeMs < 0 {
		return nil, badParams("maxAgeMs must not be negative")
	}
	var a struct {
		App         *string `json:"app"`
		Repository  *string `json:"repository"`
		PullRequest *int32  `json:"pull_request_number"`
		ProofID     *string `json:"proof_id"`
		CreatedByMe *bool   `json:"created_by_me"`
	}
	if len(p.Arguments) > 0 {
		d := json.NewDecoder(bytes.NewReader(p.Arguments))
		d.DisallowUnknownFields() // a misspelt filter must not widen the subscription
		if err := d.Decode(&a); err != nil {
			return nil, badParams("arguments: %s", strings.TrimPrefix(err.Error(), "json: "))
		}
	}
	for name, v := range map[string]*string{"app": a.App, "repository": a.Repository, "proof_id": a.ProofID} {
		if v != nil && *v == "" {
			return nil, badParams("arguments: %s must not be empty", name)
		}
	}
	if a.PullRequest != nil && (*a.PullRequest < 1 || a.Repository == nil) {
		return nil, badParams("arguments: pull_request_number must be at least 1 and needs repository")
	}
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	sel := &provav1.EventSelector{Name: p.Name, App: deref(a.App), Repository: deref(a.Repository), ProofId: deref(a.ProofID), CreatedByMe: a.CreatedByMe}
	if a.PullRequest != nil {
		sel.PullRequestNumber = *a.PullRequest
	}
	return sel, nil
}

type occurrence struct {
	EventID   string          `json:"eventId"`
	Name      string          `json:"name"`
	Timestamp time.Time       `json:"timestamp"`
	Data      json.RawMessage `json:"data"`
	Cursor    string          `json:"cursor,omitempty"`
	Meta      map[string]any  `json:"_meta,omitempty"`
}

func occurrenceOf(e *provav1.Event) occurrence {
	return occurrence{EventID: e.GetId(), Name: e.GetName(), Timestamp: e.GetCreateTime().AsTime(), Data: json.RawMessage(e.GetDataJson())}
}

// eventsHandler answers events/* for agents of teams with events on and passes everything
// else to next.
func (s *Server) eventsHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ti := auth.TokenInfoFromContext(r.Context())
		if ti == nil || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		if on, _ := ti.Extra["events"].(bool); !on {
			next.ServeHTTP(w, r)
			return
		}
		// Requests for events are small, evidence is not: look at the start only.
		body := r.Body
		head, err := io.ReadAll(io.LimitReader(body, maxEventsRequest+1))
		if err != nil {
			http.Error(w, "failed to read body", http.StatusBadRequest)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if len(head) > maxEventsRequest || json.Unmarshal(head, &req) != nil || !strings.HasPrefix(req.Method, "events/") || !validID(req.ID) {
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(head), body), body}
			next.ServeHTTP(w, r)
			return
		}
		c := &eventCall{s: s, w: w, r: r, id: req.ID, ti: ti, modern: r.Header.Get("Mcp-Protocol-Version") >= routingVersion}
		c.serve(req.Method, req.Params)
	})
}

func validID(id json.RawMessage) bool {
	return len(id) > 0 && (id[0] == '"' || id[0] == '-' || (id[0] >= '0' && id[0] <= '9'))
}

type eventCall struct {
	s  *Server
	w  http.ResponseWriter
	r  *http.Request
	id json.RawMessage
	ti *auth.TokenInfo
	// modern: protocol 2026-07-28 or later.
	modern bool
}

func (c *eventCall) api(ti *auth.TokenInfo) *apiClient {
	token, _ := ti.Extra["api_token"].(string)
	return c.s.client(c.s.origin(c.r), token)
}

func (c *eventCall) reply(result map[string]any) {
	result["resultType"] = "complete"
	c.write(http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": c.id, "result": result})
}

func (c *eventCall) fail(e *rpcError) {
	status := http.StatusOK
	if c.modern && (e.Code == codeInvalidParams || e.Code == codeHeaderMismatch) {
		status = http.StatusBadRequest
	}
	c.write(status, map[string]any{"jsonrpc": "2.0", "id": c.id, "error": e})
}

func (c *eventCall) write(status int, v any) {
	c.w.Header().Set("Content-Type", "application/json")
	c.w.WriteHeader(status)
	_ = json.NewEncoder(c.w).Encode(v)
}

func (c *eventCall) serve(method string, raw json.RawMessage) {
	if !slices.Contains([]string{"events/list", "events/poll", "events/stream", "events/subscribe", "events/unsubscribe"}, method) {
		status := http.StatusOK
		if c.modern {
			status = http.StatusNotFound
		}
		c.write(status, map[string]any{"jsonrpc": "2.0", "id": c.id, "error": &rpcError{Code: -32601, Message: fmt.Sprintf("method %q not found", method)}})
		return
	}
	var p eventParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			c.fail(badParams("params: %s", strings.TrimPrefix(err.Error(), "json: ")))
			return
		}
	}
	if err := checkRouting(c.r.Header, method, &p, c.modern); err != nil {
		c.fail(err)
		return
	}
	if method == "events/list" {
		if p.cursor() != "" {
			c.fail(badParams("cursor is not one this server gave out"))
			return
		}
		c.reply(map[string]any{"events": eventTypes})
		return
	}
	sel, err := p.selector()
	if err != nil {
		c.fail(err)
		return
	}
	switch method {
	case "events/poll":
		c.poll(&p, sel)
	case "events/stream":
		c.stream(&p, sel)
	case "events/subscribe":
		c.subscribe(&p, sel)
	case "events/unsubscribe":
		c.unsubscribe(&p, sel)
	}
}

// checkRouting checks the headers that repeat the body, as the SDK does for its own methods.
func checkRouting(h http.Header, method string, p *eventParams, modern bool) *rpcError {
	mismatch := func(name string) *rpcError {
		return &rpcError{Code: codeHeaderMismatch, Message: "HeaderMismatch: " + name + " must match the request body"}
	}
	version, _ := p.Meta[metaVersion].(string)
	if version != "" && version != h.Get("Mcp-Protocol-Version") {
		return mismatch("Mcp-Protocol-Version")
	}
	if !modern {
		return nil
	}
	if version == "" {
		return badParams("missing or invalid _meta field %q", metaVersion)
	}
	if h.Get("Mcp-Method") != method {
		return mismatch("Mcp-Method")
	}
	if method == "events/list" {
		return nil
	}
	name := h.Get("Mcp-Name")
	if v, ok := strings.CutPrefix(name, "=?base64?"); ok {
		if v, ok = strings.CutSuffix(v, "?="); ok {
			b, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				return mismatch("Mcp-Name")
			}
			name = string(b)
		}
	}
	if name == "" || name != p.Name {
		return mismatch("Mcp-Name")
	}
	return nil
}

func (c *eventCall) poll(p *eventParams, sel *provav1.EventSelector) {
	req := &provav1.PollEventsRequest{Selector: sel, Cursor: p.cursor(), MaxAgeMs: p.maxAge()}
	if p.MaxEvents != nil {
		if *p.MaxEvents < 1 {
			c.fail(badParams("maxEvents must be at least 1"))
			return
		}
		req.MaxEvents = *p.MaxEvents
	}
	res, err := c.api(c.ti).events.PollEvents(c.r.Context(), connect.NewRequest(req))
	if err != nil {
		c.fail(eventError(err))
		return
	}
	list := []occurrence{}
	for _, e := range res.Msg.GetEvents() {
		list = append(list, occurrenceOf(e))
	}
	c.reply(map[string]any{"events": list, "cursor": res.Msg.GetCursor(), "truncated": res.Msg.GetTruncated(),
		"hasMore": res.Msg.GetHasMore(), "nextPollMs": nextPoll.Milliseconds()})
}

func (c *eventCall) subscribe(p *eventParams, sel *provav1.EventSelector) {
	if p.Delivery.Mode != "webhook" {
		c.fail(&rpcError{Code: codeUnsupported, Message: "Unsupported: events/subscribe delivers to webhooks", Data: map[string]any{"feature": "deliveryMode", "value": p.Delivery.Mode}})
		return
	}
	req := &provav1.SubscribeEventsRequest{Selector: sel, Url: p.Delivery.URL, Secret: p.Delivery.Secret, Cursor: p.cursor(), MaxAgeMs: p.maxAge()}
	switch ttl := string(p.TTLMs); ttl {
	case "":
	case "null": // asks for no expiry: grant the longest there is
		req.TtlMs = (365 * 24 * time.Hour).Milliseconds()
	default:
		if err := json.Unmarshal(p.TTLMs, &req.TtlMs); err != nil || req.TtlMs < 1 {
			c.fail(badParams("ttlMs must be a positive number of milliseconds or null"))
			return
		}
	}
	res, err := c.api(c.ti).events.SubscribeEvents(c.r.Context(), connect.NewRequest(req))
	if err != nil {
		c.fail(eventError(err))
		return
	}
	m := res.Msg
	out := map[string]any{"id": m.GetId(), "refreshBefore": m.GetRefreshBefore().AsTime(), "cursor": m.GetCursor(), "truncated": m.GetTruncated()}
	if d := m.GetDeliveryStatus(); d != nil {
		st := map[string]any{"active": d.GetActive(), "lastDeliveryAt": nil, "lastError": nil}
		if t := d.GetLastDeliveryTime(); t != nil {
			st["lastDeliveryAt"] = t.AsTime()
		}
		if e := d.GetLastError(); e != "" {
			st["lastError"] = e
		}
		if t := d.GetFailedSince(); t != nil {
			st["failedSince"] = t.AsTime()
		}
		out["deliveryStatus"] = st
	}
	c.reply(out)
}

func (c *eventCall) unsubscribe(p *eventParams, sel *provav1.EventSelector) {
	if p.Delivery.URL == "" {
		c.fail(badParams("delivery.url is required"))
		return
	}
	if _, err := c.api(c.ti).events.UnsubscribeEvents(c.r.Context(), connect.NewRequest(&provav1.UnsubscribeEventsRequest{Selector: sel, Url: p.Delivery.URL})); err != nil {
		c.fail(eventError(err))
		return
	}
	c.reply(map[string]any{})
}

// --- stream ---

// EndEventStreams closes every open event stream, so that a shutdown does not wait for them.
// Clients reconnect with their cursor.
func (s *Server) EndEventStreams() { s.endOnce.Do(func() { close(s.done) }) }

func (s *Server) openStream(agent string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[agent] >= maxAgentStreams {
		return false
	}
	s.streams[agent]++
	return true
}

func (s *Server) closeStream(agent string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams[agent]--; s.streams[agent] <= 0 {
		delete(s.streams, agent)
	}
}

func (c *eventCall) stream(p *eventParams, sel *provav1.EventSelector) {
	beat := defaultHeartbeat
	if p.HeartbeatMs != nil {
		if *p.HeartbeatMs < 1 {
			c.fail(badParams("heartbeatMs must be positive"))
			return
		}
		beat = time.Duration(min(max(*p.HeartbeatMs, minHeartbeat.Milliseconds()), defaultHeartbeat.Milliseconds())) * time.Millisecond
	}
	if !c.s.openStream(c.ti.UserID) {
		c.fail(&rpcError{Code: codeResourceExhausted, Message: "ResourceExhausted", Data: map[string]any{"limit": "streams", "max": maxAgentStreams}})
		return
	}
	defer c.s.closeStream(c.ti.UserID)
	ctx, cancel := context.WithCancel(c.r.Context())
	defer cancel()
	go func() {
		select {
		case <-c.s.done:
			cancel()
		case <-ctx.Done():
		}
	}()

	req := &provav1.PollEventsRequest{Selector: sel, Cursor: p.cursor(), MaxAgeMs: p.maxAge()}
	res, err := c.api(c.ti).events.PollEvents(ctx, connect.NewRequest(req))
	if err != nil {
		c.fail(eventError(err))
		return
	}
	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache, no-transform") // no-transform: proxies must not compress, which buffers
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(c.w)
	send := func(v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteWithin)) // a client that stopped reading
		if _, err := fmt.Fprintf(c.w, "data: %s\n\n", b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	meta := map[string]any{metaSubscription: c.id}
	notify := func(kind string, params map[string]any) bool {
		params["_meta"] = meta
		return send(map[string]any{"jsonrpc": "2.0", "method": "notifications/events/" + kind, "params": params})
	}
	end := func() {
		send(map[string]any{"jsonrpc": "2.0", "id": c.id, "result": map[string]any{"resultType": "complete", "_meta": meta}})
	}
	active := func(m *provav1.PollEventsResponse) bool {
		return notify("active", map[string]any{"cursor": m.GetStartCursor(), "truncated": m.GetTruncated(), "heartbeatMs": beat.Milliseconds()})
	}

	if !active(res.Msg) {
		return
	}
	req.MaxAgeMs = 0
	token := strings.TrimSpace(c.r.Header.Get("Authorization"))
	if _, t, ok := strings.Cut(token, " "); ok {
		token = strings.TrimSpace(t)
	}
	quiet := time.Now()
	for failures := 0; ; {
		if m := res.Msg; m != nil {
			for _, e := range m.GetEvents() {
				o := occurrenceOf(e)
				o.Cursor, o.Meta = e.GetCursor(), meta
				if !send(map[string]any{"jsonrpc": "2.0", "method": "notifications/events/event", "params": o}) {
					return
				}
				quiet = time.Now()
			}
			req.Cursor = cmp.Or(m.GetCursor(), req.Cursor)
		}
		if ctx.Err() == nil && time.Since(quiet) >= beat-50*time.Millisecond {
			if !notify("heartbeat", map[string]any{"cursor": req.Cursor}) {
				return
			}
			quiet = time.Now()
		}
		req.WaitMs = int32(max(beat-time.Since(quiet), 0).Milliseconds()) + 1

		// The client's token is checked again each round: a revoked one gets no more events.
		ti, err := c.s.verify(ctx, c.s.origin(c.r), token)
		if errors.Is(err, auth.ErrInvalidToken) {
			end() // expired or revoked: the client's next request is answered 401
			return
		}
		if err == nil {
			res, err = c.api(ti).events.PollEvents(ctx, connect.NewRequest(req))
		}
		if ctx.Err() != nil {
			if c.r.Context().Err() == nil {
				end() // shutting down
			}
			return
		}
		if err == nil {
			failures = 0
			if res.Msg.GetTruncated() && !active(res.Msg) {
				return
			}
			continue
		}
		res = &connect.Response[provav1.PollEventsResponse]{}
		if e := eventError(err); e.Code != codeInternal && e.Code != codeResourceExhausted {
			notify("terminated", map[string]any{"error": e})
			end()
			return
		}
		if failures++; failures == 1 {
			if !notify("error", map[string]any{"error": &rpcError{Code: codeInternal, Message: "Prova could not be reached; still trying"}}) {
				return
			}
			quiet = time.Now()
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(time.Duration(failures)*time.Second, 10*time.Second)):
		}
	}
}
