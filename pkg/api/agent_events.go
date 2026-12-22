package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/events"
	"github.com/nomukaiki/prova-observer/pkg/live"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Events for agents (ADR 0051). The MCP server offers them as the MCP events extension and
// calls these methods as the agent; events.Dispatcher delivers to webhooks.

// CallbackErrorHeader carries the category of a callback failure on SubscribeEvents errors.
const CallbackErrorHeader = "Prova-Callback-Error"

const (
	maxAgentSubscriptions = 50
	maxTeamSubscriptions  = 500
	// verifiedFor is how long a callback URL that echoed a challenge is trusted for the same
	// agent.
	verifiedFor = 24 * time.Hour
	// oldSecretFor is how long deliveries are also signed with a replaced secret.
	oldSecretFor = 10 * time.Minute
	maxPollWait  = 25 * time.Second
)

// GetEventSettings implements EventService.
func (s *Server) GetEventSettings(ctx context.Context, _ *connect.Request[provav1.GetEventSettingsRequest]) (*connect.Response[provav1.GetEventSettingsResponse], error) {
	p := principal(ctx)
	if p.Kind != auth.KindUser && p.Kind != auth.KindOperator {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("people only"))
	}
	e, err := s.st.GetEventSettings(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "events")
	}
	return connect.NewResponse(&provav1.GetEventSettingsResponse{Available: s.o.Events != nil, Enabled: e.Enabled,
		SubscriptionCount: int32(e.Subscriptions), UpdatedBy: e.UpdatedBy, UpdateTime: tsp(e.UpdatedAt)}), nil
}

// SetEventSettings implements EventService.
func (s *Server) SetEventSettings(ctx context.Context, req *connect.Request[provav1.SetEventSettingsRequest]) (*connect.Response[provav1.SetEventSettingsResponse], error) {
	p, on := principal(ctx), req.Msg.GetEnabled()
	if !isTeamAdmin(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can turn events on or off"))
	}
	if on && s.o.Events == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this deployment does not deliver events"))
	}
	if err := s.st.SetEventsEnabled(ctx, p.OrgID, p.UserID, on); err != nil {
		return nil, storeErr(err, "events")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "events.set", "", map[string]any{"enabled": on})
	return connect.NewResponse(&provav1.SetEventSettingsResponse{Enabled: on}), nil
}

// subscriber checks that the caller is an agent of a team with events on.
func (s *Server) subscriber(ctx context.Context) (*auth.Principal, error) {
	p := principal(ctx)
	if p.Kind != auth.KindAgent {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only MCP clients subscribe to events"))
	}
	on, err := s.st.EventsEnabled(ctx, p.OrgID)
	if err != nil {
		return nil, storeErr(err, "events")
	}
	if !on || s.o.Events == nil {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("events are off for this team: a team admin turns them on in Prova under Settings > MCP clients"))
	}
	return p, nil
}

func selector(m *provav1.EventSelector) (string, store.EventFilter, error) {
	f := store.EventFilter{App: m.GetApp(), Repository: m.GetRepository(), PullRequest: int(m.GetPullRequestNumber()), ProofID: m.GetProofId(), CreatedByMe: m.CreatedByMe}
	if !events.Known(m.GetName()) {
		return "", f, invalid("unknown event %q: subscribe to one of %s", m.GetName(), strings.Join(events.Names, ", "))
	}
	if len(f.App) > 200 || len(f.Repository) > 300 {
		return "", f, invalid("app or repository is too long")
	}
	if f.Repository != "" && strings.Count(f.Repository, "/") != 1 {
		return "", f, invalid("repository must be OWNER/REPO")
	}
	if f.PullRequest < 0 || (f.PullRequest > 0 && f.Repository == "") {
		return "", f, invalid("pull_request_number needs repository")
	}
	if f.ProofID != "" {
		if _, err := parseID("proof_id", f.ProofID); err != nil {
			return "", f, err
		}
	}
	return m.GetName(), f, nil
}

// checkSelected refuses filters on an app or proof the caller cannot read, instead of a
// subscription that would stay silent.
func (s *Server) checkSelected(ctx context.Context, f store.EventFilter) error {
	if f.App != "" {
		if _, _, err := s.loadApp(ctx, f.App); err != nil {
			return err
		}
	}
	if f.ProofID != "" {
		id, err := parseID("proof_id", f.ProofID)
		if err != nil {
			return err
		}
		if _, err := s.getProof(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func eventCursor(c string) (*int64, error) {
	n, err := events.ParseCursor(c)
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	return n, nil
}

// millis reads a client's duration, bounded so that it cannot overflow.
func millis(ms int64) time.Duration {
	return time.Duration(min(max(ms, 0), int64(365*24*time.Hour/time.Millisecond))) * time.Millisecond
}

// PollEvents implements EventService.
func (s *Server) PollEvents(ctx context.Context, req *connect.Request[provav1.PollEventsRequest]) (*connect.Response[provav1.PollEventsResponse], error) {
	p, err := s.subscriber(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	name, f, err := selector(m.GetSelector())
	if err != nil {
		return nil, err
	}
	cursor, err := eventCursor(m.GetCursor())
	if err != nil {
		return nil, err
	}
	if err := s.checkSelected(ctx, f); err != nil {
		return nil, err
	}
	rd, err := s.reader(ctx)
	if err != nil {
		return nil, err
	}
	limit := int(m.GetMaxEvents())
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 100)
	wait := min(millis(int64(m.GetWaitMs())), maxPollWait)
	var changed <-chan string
	if wait > 0 && s.o.Live != nil {
		// Subscribed before the first look, so nothing falls in between.
		ch, stop := s.o.Live.Subscribe(p.OrgID)
		defer stop()
		changed = ch
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	out := &provav1.PollEventsResponse{}
	age := millis(m.GetMaxAgeMs())
	for waited := false; ; waited = true {
		if waited {
			if _, err := s.subscriber(ctx); err != nil {
				return nil, err // turned off meanwhile
			}
		}
		pos, last, truncated, err := s.st.EventPosition(ctx, p.OrgID, cursor, age)
		if err != nil {
			return nil, storeErr(err, "events")
		}
		out.Truncated = out.Truncated || truncated
		if out.StartCursor == "" || truncated {
			out.StartCursor = events.Cursor(pos)
		}
		list, err := s.st.ListEvents(ctx, store.EventQuery{Org: p.OrgID, Agent: p.AgentID, Reader: rd, Name: name, Filter: f, After: pos, To: last, Limit: limit + 1})
		if err != nil {
			return nil, storeErr(err, "events")
		}
		if waited && len(list) > 0 {
			// The caller may have lost access while it waited: its next request is checked
			// afresh and gets them.
			out.Cursor, out.HasMore = events.Cursor(pos), true
			return connect.NewResponse(out), nil
		}
		next := last
		if len(list) > limit {
			list, out.HasMore = list[:limit], true
			next = list[limit-1].Seq
		}
		for _, e := range list {
			b, err := json.Marshal(events.DataOf(e, s.publicURL(ctx)))
			if err != nil {
				return nil, err
			}
			out.Events = append(out.Events, &provav1.Event{Id: events.EventID(p.AgentID, name, f, e.ID), Name: e.Name, CreateTime: ts(e.CreatedAt), DataJson: string(b), Cursor: events.Cursor(e.Seq)})
		}
		out.Cursor = events.Cursor(next)
		if len(list) > 0 || out.Truncated || wait == 0 {
			return connect.NewResponse(out), nil
		}
		cursor, age = &next, 0
		again := time.NewTimer(5 * time.Second) // also covers a deployment without live updates
		select {
		case <-ctx.Done():
			again.Stop()
			return nil, ctx.Err()
		case <-deadline.C:
			wait = 0 // one last look
		case t, ok := <-changed:
			if !ok {
				changed = nil
			} else if t != live.TopicProofs && t != live.TopicComments && t != live.TopicAll {
				again.Stop()
				continue
			}
		case <-again.C:
		}
		again.Stop()
	}
}

// SubscribeEvents implements EventService.
func (s *Server) SubscribeEvents(ctx context.Context, req *connect.Request[provav1.SubscribeEventsRequest]) (*connect.Response[provav1.SubscribeEventsResponse], error) {
	p, err := s.subscriber(ctx)
	if err != nil {
		return nil, err
	}
	m, ev := req.Msg, s.o.Events
	name, f, err := selector(m.GetSelector())
	if err != nil {
		return nil, err
	}
	if err := ev.CheckURL(m.GetUrl()); err != nil {
		return nil, invalid("%s", err.Error())
	}
	if _, err := events.ParseSecret(m.GetSecret()); err != nil {
		return nil, invalid("%s", err.Error())
	}
	cursor, err := eventCursor(m.GetCursor())
	if err != nil {
		return nil, err
	}
	if err := s.checkSelected(ctx, f); err != nil {
		return nil, err
	}

	now := time.Now()
	sub := store.EventSubscription{ID: events.SubscriptionID(p.AgentID, m.GetUrl(), name, f), OrgID: p.OrgID, AgentID: p.AgentID,
		Name: name, Filter: f, URL: m.GetUrl(), ExpiresAt: now.Add(events.GrantTTL(millis(m.GetTtlMs())))}
	out := &provav1.SubscribeEventsResponse{Id: sub.ID, RefreshBefore: ts(sub.ExpiresAt)}
	cur, err := s.st.GetEventSubscription(ctx, sub.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		ofAgent, ofTeam, err := s.st.CountEventSubscriptions(ctx, p.OrgID, p.AgentID)
		if err != nil {
			return nil, storeErr(err, "subscriptions")
		}
		if ofAgent >= maxAgentSubscriptions || ofTeam >= maxTeamSubscriptions {
			return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("too many subscriptions: at most %d per MCP client and %d per team", maxAgentSubscriptions, maxTeamSubscriptions))
		}
		if sub.Position, _, out.Truncated, err = s.st.EventPosition(ctx, p.OrgID, cursor, millis(m.GetMaxAgeMs())); err != nil {
			return nil, storeErr(err, "events")
		}
	case err != nil:
		return nil, storeErr(err, "subscription")
	default:
		out.DeliveryStatus = &provav1.EventDeliveryStatus{Active: cur.Active, LastDeliveryTime: tsp(cur.LastDeliveryAt), LastError: cur.LastError, FailedSince: tsp(cur.FailedSince)}
		if ev.SameSecret(cur.SecretSealed, m.GetSecret()) {
			sub.OldSecretSealed, sub.OldSecretUntil = cur.OldSecretSealed, cur.OldSecretUntil
		} else {
			until := now.Add(oldSecretFor)
			sub.OldSecretSealed, sub.OldSecretUntil = cur.SecretSealed, &until
		}
	}

	if sub.VerifiedAt, err = s.st.EventCallbackVerified(ctx, p.AgentID, sub.URL); err != nil {
		return nil, storeErr(err, "subscription")
	}
	if now.Sub(sub.VerifiedAt) > verifiedFor {
		if err := ev.Verify(ctx, sub.ID, sub.URL, m.GetSecret()); err != nil {
			var ce *events.CallbackError
			switch {
			case errors.As(err, &ce):
				out := connect.NewError(connect.CodeFailedPrecondition, ce)
				out.Meta().Set(CallbackErrorHeader, ce.Reason)
				return nil, out
			case errors.Is(err, events.ErrTooManyChecks):
				return nil, connect.NewError(connect.CodeResourceExhausted, err)
			}
			return nil, storeErr(err, "callback")
		}
		sub.VerifiedAt = now
	}
	if sub.SecretSealed, err = ev.Seal(m.GetSecret()); err != nil {
		return nil, storeErr(err, "subscription")
	}
	if err := s.st.SaveEventSubscription(ctx, sub); err != nil {
		return nil, storeErr(err, "subscription")
	}
	if out.DeliveryStatus == nil {
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "events.subscribe", sub.ID, map[string]any{"event": name, "host": callbackHost(sub.URL)})
	}
	mark, err := s.st.EventWatermark(ctx, sub.ID, 0)
	if err != nil {
		return nil, storeErr(err, "subscription")
	}
	out.Cursor = events.Cursor(mark)
	return connect.NewResponse(out), nil
}

// UnsubscribeEvents implements EventService. It works while events are off too.
func (s *Server) UnsubscribeEvents(ctx context.Context, req *connect.Request[provav1.UnsubscribeEventsRequest]) (*connect.Response[provav1.UnsubscribeEventsResponse], error) {
	p := principal(ctx)
	if p.Kind != auth.KindAgent {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only MCP clients subscribe to events"))
	}
	name, f, err := selector(req.Msg.GetSelector())
	if err != nil {
		return nil, err
	}
	id := events.SubscriptionID(p.AgentID, req.Msg.GetUrl(), name, f)
	gone, err := s.st.DeleteEventSubscription(ctx, id)
	if err != nil {
		return nil, storeErr(err, "subscription")
	}
	if gone {
		s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "events.unsubscribe", id, nil)
	}
	return connect.NewResponse(&provav1.UnsubscribeEventsResponse{}), nil
}

// callbackHost is what the audit log keeps of a callback URL: its path may be a secret.
func callbackHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}
