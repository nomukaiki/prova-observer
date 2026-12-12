package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/auth"
	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Slack (ADR 0026). A team admin opens /slack/install from Settings; Prova sends
// them to Slack's install page with a state signed like the GitHub install state (team,
// person, origin, page to return to). Slack returns to the redirect URL, /slack/oauth, where
// Prova exchanges the code for the workspace's bot token, seals it and stores it for the team
// named in the state. Each application then lists channels and people and the notifications
// each gets (new proofs, reviews, comments); the team's own list hears about new
// applications. The worker sends the messages.

// slackEventDelay gives an agent time to attach evidence before its new proof is announced.
const slackEventDelay = time.Minute

func (s *Server) slackRedirectURL(ctx context.Context) string {
	if s.o.Slack.RedirectURL != "" {
		return s.o.Slack.RedirectURL
	}
	return s.publicURL(ctx) + "/slack/oauth"
}

// slackInstall sends a signed-in team admin to Slack's install page.
func (s *Server) slackInstall(w http.ResponseWriter, r *http.Request) {
	p, err := s.o.Auth.Authenticate(r)
	if err != nil {
		s.log.Error("slack install: authenticate", "err", err)
		s.installPage(w, http.StatusServiceUnavailable, "Prova is unavailable", "Try again in a moment.", "")
		return
	}
	origin := s.publicURL(r.Context())
	if p == nil {
		if s.o.Auth.Sessions != nil {
			http.Redirect(w, r, s.o.Auth.Sessions.SignInPath()+"?return="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		s.installPage(w, http.StatusUnauthorized, "Sign in first", "Sign in to Prova, then use Add to Slack again.", origin)
		return
	}
	if !isTeamAdmin(p) {
		s.installPage(w, http.StatusForbidden, "Ask a team admin", "Only team admins can connect Slack to this team.", origin)
		return
	}
	back := returnPath(r.URL.Query().Get("return"))
	if back == "" && r.URL.Query().Get("return") == "/settings" {
		back = "/settings"
	}
	state := s.signState(slackInstallPurpose, installState{Org: p.OrgID, User: p.UserID, Origin: origin, Return: back,
		Expires: time.Now().Add(installStateTTL).Unix()})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, s.o.Slack.AuthorizeURL(state, s.slackRedirectURL(r.Context())), http.StatusFound)
}

// slackOAuth is the Slack app's redirect URL.
func (s *Server) slackOAuth(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	st, err := s.verifyState(slackInstallPurpose, q.Get("state"), time.Now())
	if err != nil {
		s.installPage(w, http.StatusBadRequest, "That link has expired", "Open Prova and use Add to Slack again.", "")
		return
	}
	if q.Get("error") != "" || q.Get("code") == "" {
		s.installPage(w, http.StatusOK, "Slack was not connected", "Nothing changed. You can use Add to Slack again at any time.", st.Origin)
		return
	}
	ctx := r.Context()
	// The person must still be an admin of the team the state names.
	if st.User != uuid.Nil {
		role, err := s.st.Role(ctx, st.Org, st.User)
		if err != nil {
			s.log.Error("slack oauth: role", "err", err)
			s.installPage(w, http.StatusServiceUnavailable, "Prova is unavailable", "Try again in a moment.", st.Origin)
			return
		}
		if role != store.RoleOwner {
			s.installPage(w, http.StatusForbidden, "Ask a team admin", "Only team admins can connect Slack to this team.", st.Origin)
			return
		}
	}
	in, err := s.o.Slack.Exchange(ctx, q.Get("code"), s.slackRedirectURL(ctx))
	if err != nil {
		s.log.Warn("slack oauth: code exchange", "err", err)
		s.installPage(w, http.StatusBadRequest, "Slack did not confirm the install", "Open Prova and use Add to Slack again.", st.Origin)
		return
	}
	wsURL, err := s.o.Slack.WorkspaceURL(ctx, in.BotToken)
	if err != nil {
		s.log.Warn("slack oauth: auth.test", "err", err)
	}
	sealed, err := s.o.Slack.Seal(in.BotToken)
	if err == nil {
		err = s.st.SaveSlackWorkspace(ctx, store.SlackWorkspace{OrgID: st.Org, TeamID: in.TeamID, TeamName: in.TeamName, TeamURL: wsURL,
			BotUserID: in.BotUserID, BotToken: sealed, ConnectedBy: st.User})
	}
	if err != nil {
		s.log.Error("slack oauth: save", "err", err)
		s.installPage(w, http.StatusServiceUnavailable, "Prova is unavailable", "Try again in a moment.", st.Origin)
		return
	}
	s.st.Audit(ctx, st.Org, string(auth.KindUser), st.User.String(), "slack.connect", in.TeamID, map[string]any{"workspace": in.TeamName})
	s.log.Info("slack workspace connected", "slack_team", in.TeamID)
	back := st.Return
	if back == "" {
		back = "/settings"
	}
	http.Redirect(w, r, st.Origin+back+"?slack=connected", http.StatusFound)
}

// slackScope is what a Slack settings call is about: one app, or the team's list.
type slackScope struct {
	app       store.App // zero for the team's list
	canManage bool
}

func (s *Server) slackScope(ctx context.Context, appRef string) (slackScope, error) {
	p := principal(ctx)
	if appRef == "" {
		return slackScope{canManage: isTeamAdmin(p)}, nil
	}
	if _, err := uuid.Parse(appRef); err != nil {
		return slackScope{}, invalid("application_id must be an id")
	}
	a, _, err := s.loadApp(ctx, appRef)
	if err != nil {
		return slackScope{}, err
	}
	role, err := s.appRole(ctx, a.Name)
	if err != nil {
		return slackScope{}, err
	}
	return slackScope{app: a, canManage: role == store.AppEditor}, nil
}

func (s *Server) slackOff() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("Slack is not set up on this Prova server"))
}

// slackWorkspace returns the team's workspace and its bot token.
func (s *Server) slackWorkspace(ctx context.Context) (store.SlackWorkspace, string, error) {
	if s.o.Slack == nil {
		return store.SlackWorkspace{}, "", s.slackOff()
	}
	ws, err := s.st.GetSlackWorkspace(ctx, principal(ctx).OrgID)
	if errors.Is(err, store.ErrNotFound) {
		return ws, "", connect.NewError(connect.CodeFailedPrecondition, errors.New("connect a Slack workspace first"))
	}
	if err != nil {
		return ws, "", storeErr(err, "slack workspace")
	}
	tok, err := s.o.Slack.Open(ws.BotToken)
	if err != nil {
		return ws, "", connect.NewError(connect.CodeFailedPrecondition, errors.New("connect Slack again: the stored token no longer opens"))
	}
	return ws, tok, nil
}

// slackCallErr maps a Slack Web API failure to a Connect error.
func (s *Server) slackCallErr(err error, what string) error {
	if slack.Revoked(err) {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("Slack no longer accepts Prova's token: connect Slack again"))
	}
	s.log.Warn("slack call", "what", what, "err", err)
	return connect.NewError(connect.CodeUnavailable, fmt.Errorf("Slack is not answering (%s)", what))
}

func toSlackSubscription(v store.SlackSubscription, canRemove bool) *provav1.SlackSubscription {
	out := &provav1.SlackSubscription{
		Id: v.ID.String(), ChannelId: v.ChannelID, ChannelName: v.ChannelName,
		UserName: v.UserName, UserEmail: v.UserEmail, CreateTime: timestamppb.New(v.CreatedAt), CanRemove: canRemove, Events: v.Events,
	}
	if v.AppID != uuid.Nil {
		out.ApplicationId = v.AppID.String()
	}
	if v.UserID != uuid.Nil {
		out.UserId = v.UserID.String()
	}
	return out
}

// GetSlackSettings implements SlackService.
func (s *Server) GetSlackSettings(ctx context.Context, req *connect.Request[provav1.GetSlackSettingsRequest]) (*connect.Response[provav1.GetSlackSettingsResponse], error) {
	p := principal(ctx)
	sc, err := s.slackScope(ctx, req.Msg.GetApplicationId())
	if err != nil {
		return nil, err
	}
	out := &provav1.GetSlackSettingsResponse{Available: s.o.Slack != nil, CanConnect: isTeamAdmin(p), CanManage: sc.canManage}
	if s.o.Slack == nil {
		return connect.NewResponse(out), nil
	}
	out.ConnectUrl = s.publicURL(ctx) + "/slack/install"
	ws, err := s.st.GetSlackWorkspace(ctx, p.OrgID)
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewResponse(out), nil
	}
	if err != nil {
		return nil, storeErr(err, "slack workspace")
	}
	out.Workspace = &provav1.SlackWorkspace{TeamId: ws.TeamID, Name: ws.TeamName, Url: ws.TeamURL, ConnectedBy: ws.ConnectedByName,
		ConnectTime: timestamppb.New(ws.CreatedAt)}
	subs, err := s.st.ListSlackSubscriptions(ctx, p.OrgID, sc.app.ID)
	if err != nil {
		return nil, storeErr(err, "subscriptions")
	}
	for _, v := range subs {
		out.Subscriptions = append(out.Subscriptions, toSlackSubscription(v, sc.canManage || (v.UserID != uuid.Nil && v.UserID == p.UserID)))
	}
	return connect.NewResponse(out), nil
}

// ListSlackChannels implements SlackService.
func (s *Server) ListSlackChannels(ctx context.Context, _ *connect.Request[provav1.ListSlackChannelsRequest]) (*connect.Response[provav1.ListSlackChannelsResponse], error) {
	_, tok, err := s.slackWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	chans, err := s.o.Slack.Channels(ctx, tok, 2000)
	if err != nil {
		return nil, s.slackCallErr(err, "channels")
	}
	out := &provav1.ListSlackChannelsResponse{}
	for _, c := range chans {
		out.Channels = append(out.Channels, &provav1.SlackChannel{Id: c.ID, Name: c.Name, IsPrivate: c.IsPrivate})
	}
	return connect.NewResponse(out), nil
}

// AddSlackSubscription implements SlackService.
func (s *Server) AddSlackSubscription(ctx context.Context, req *connect.Request[provav1.AddSlackSubscriptionRequest]) (*connect.Response[provav1.AddSlackSubscriptionResponse], error) {
	p, m := principal(ctx), req.Msg
	if (m.GetChannelId() == "") == (m.GetUserId() == "") {
		return nil, invalid("set one of channel_id and user_id")
	}
	sc, err := s.slackScope(ctx, m.GetApplicationId())
	if err != nil {
		return nil, err
	}
	ws, tok, err := s.slackWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	events, err := slackEvents(sc, m.GetEvents())
	if err != nil {
		return nil, err
	}
	sub := store.SlackSubscription{OrgID: p.OrgID, AppID: sc.app.ID, CreatedBy: p.UserID, Events: events}
	if id := m.GetChannelId(); id != "" {
		if !sc.canManage {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New(manageWho(sc)+" can add channels"))
		}
		if len(id) > 40 || strings.ContainsAny(id, " /?#&") {
			return nil, invalid("channel_id is not a Slack channel")
		}
		c, err := s.o.Slack.Channel(ctx, tok, id)
		if slack.Code(err) == "channel_not_found" {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("channel not found: for a private channel, invite Prova to it first"))
		}
		if err != nil {
			return nil, s.slackCallErr(err, "channel")
		}
		if c.IsPrivate && !c.IsMember {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("invite Prova to the private channel first (/invite @Prova)"))
		}
		sub.ChannelID, sub.ChannelName = c.ID, c.Name
	} else {
		user, err := parseID("user_id", m.GetUserId())
		if err != nil {
			return nil, err
		}
		if user != p.UserID && !sc.canManage {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New(manageWho(sc)+" can add other people"))
		}
		role, err := s.st.Role(ctx, p.OrgID, user)
		if err != nil {
			return nil, storeErr(err, "member")
		}
		if role == "" {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("person not found"))
		}
		if sc.app.ID != uuid.Nil && role != store.RoleOwner {
			ar, err := s.st.AppRole(ctx, p.OrgID, sc.app.Name, user)
			if err != nil {
				return nil, storeErr(err, "app")
			}
			if ar == "" {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this person cannot see "+sc.app.Name+": give them access first"))
			}
		}
		u, err := s.st.GetUser(ctx, user)
		if err != nil {
			return nil, storeErr(err, "person")
		}
		sid, err := s.o.Slack.UserByEmail(ctx, tok, u.Email)
		if errors.Is(err, slack.ErrNoUser) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("nobody in the Slack workspace %s uses %s", ws.TeamName, u.Email))
		}
		if err != nil {
			return nil, s.slackCallErr(err, "people")
		}
		sub.UserID, sub.SlackUserID, sub.UserName, sub.UserEmail = user, sid, u.Name, u.Email
	}
	existing, err := s.st.ListSlackSubscriptions(ctx, p.OrgID, sc.app.ID)
	if err != nil {
		return nil, storeErr(err, "subscription")
	}
	for _, e := range existing {
		if (sub.ChannelID != "" && e.ChannelID == sub.ChannelID) || (sub.UserID != uuid.Nil && e.UserID == sub.UserID) {
			return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("already subscribed"))
		}
	}
	// Say hello first: the channel or person sees at once that Prova can reach them, and a
	// refusal shows up here instead of as silence later.
	target := sub.ChannelID
	if target == "" {
		target = sub.SlackUserID
	}
	if err := s.o.Slack.Post(ctx, tok, slack.Message{Channel: target, Text: slackWelcome(sc, events, sub.ChannelID == "")}); err != nil {
		if code := slack.Code(err); code != "" && !slack.Revoked(err) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("Slack refused Prova's message (%s)", code))
		}
		return nil, s.slackCallErr(err, "post")
	}
	out, err := s.st.AddSlackSubscription(ctx, sub)
	if errors.Is(err, store.ErrSubscriptionExists) {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("already subscribed"))
	}
	if err != nil {
		return nil, storeErr(err, "subscription")
	}
	out.UserName, out.UserEmail = sub.UserName, sub.UserEmail
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "slack.subscribe", out.ID.String(), map[string]any{"app": sc.app.ID.String(), "channel": sub.ChannelID, "user": m.GetUserId()})
	return connect.NewResponse(&provav1.AddSlackSubscriptionResponse{Subscription: toSlackSubscription(out, true)}), nil
}

// slackWelcome is the first message a new channel or person gets, saying what will follow.
func slackWelcome(sc slackScope, events []string, person bool) string {
	labels := map[string]string{store.SlackNotifyProofs: "new proofs", store.SlackNotifyReviews: "reviews",
		store.SlackNotifyComments: "comments", store.SlackNotifyApps: "new applications"}
	var what []string
	for _, e := range events {
		what = append(what, labels[e])
	}
	list := strings.Join(what, ", ")
	if n := len(what); n > 1 {
		list = strings.Join(what[:n-1], ", ") + " and " + what[n-1]
	}
	where := ""
	if sc.app.ID != uuid.Nil {
		where = " in " + slack.Escape(sc.app.Name)
	}
	if person {
		return "Hi! Prova will send you " + list + where + " here."
	}
	return "Hi! Prova will post " + list + where + " in this channel."
}

// appNotifications are the notifications an application's subscriptions can get.
var appNotifications = []string{store.SlackNotifyProofs, store.SlackNotifyReviews, store.SlackNotifyComments}

// slackEvents validates the notifications asked for: the team's list always gets new
// applications; an application's subscriptions get a non-empty subset of appNotifications
// (new proofs when none is given).
func slackEvents(sc slackScope, in []string) ([]string, error) {
	if sc.app.ID == uuid.Nil {
		return []string{store.SlackNotifyApps}, nil
	}
	if len(in) == 0 {
		return []string{store.SlackNotifyProofs}, nil
	}
	var out []string
	for _, n := range appNotifications {
		for _, v := range in {
			if v == n {
				out = append(out, n)
				break
			}
		}
	}
	for _, v := range in {
		if !slices.Contains(appNotifications, v) {
			return nil, invalid("events must be among proofs, reviews and comments")
		}
	}
	return out, nil
}

func manageWho(sc slackScope) string {
	if sc.app.ID == uuid.Nil {
		return "only team admins"
	}
	return "only editors of " + sc.app.Name
}

// slackSubscriptionScope loads a subscription with what it is about, and checks the caller
// may change it: a manager of its scope, or the person it notifies.
func (s *Server) slackSubscriptionScope(ctx context.Context, raw string) (store.SlackSubscription, slackScope, error) {
	p := principal(ctx)
	id, err := parseID("id", raw)
	if err != nil {
		return store.SlackSubscription{}, slackScope{}, err
	}
	sub, err := s.st.GetSlackSubscription(ctx, p.OrgID, id)
	if err != nil {
		return sub, slackScope{}, storeErr(err, "subscription")
	}
	ref := ""
	if sub.AppID != uuid.Nil {
		ref = sub.AppID.String()
	}
	sc, err := s.slackScope(ctx, ref)
	if connect.CodeOf(err) == connect.CodeNotFound {
		return sub, sc, connect.NewError(connect.CodeNotFound, errors.New("subscription not found"))
	}
	if err != nil {
		return sub, sc, err
	}
	if !sc.canManage && (sub.UserID == uuid.Nil || sub.UserID != p.UserID) {
		return sub, sc, connect.NewError(connect.CodePermissionDenied, errors.New(manageWho(sc)+" can change this"))
	}
	return sub, sc, nil
}

// UpdateSlackSubscription implements SlackService.
func (s *Server) UpdateSlackSubscription(ctx context.Context, req *connect.Request[provav1.UpdateSlackSubscriptionRequest]) (*connect.Response[provav1.UpdateSlackSubscriptionResponse], error) {
	p := principal(ctx)
	sub, sc, err := s.slackSubscriptionScope(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if len(req.Msg.GetEvents()) == 0 {
		return nil, invalid("pick at least one notification, or remove the subscription")
	}
	events, err := slackEvents(sc, req.Msg.GetEvents())
	if err != nil {
		return nil, err
	}
	if err := s.st.SetSlackSubscriptionEvents(ctx, p.OrgID, sub.ID, events); err != nil {
		return nil, storeErr(err, "subscription")
	}
	sub.Events = events
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "slack.update", sub.ID.String(), map[string]any{"events": events})
	return connect.NewResponse(&provav1.UpdateSlackSubscriptionResponse{Subscription: toSlackSubscription(sub, true)}), nil
}

// RemoveSlackSubscription implements SlackService.
func (s *Server) RemoveSlackSubscription(ctx context.Context, req *connect.Request[provav1.RemoveSlackSubscriptionRequest]) (*connect.Response[provav1.RemoveSlackSubscriptionResponse], error) {
	p := principal(ctx)
	sub, _, err := s.slackSubscriptionScope(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.st.DeleteSlackSubscription(ctx, p.OrgID, sub.ID); err != nil {
		return nil, storeErr(err, "subscription")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "slack.unsubscribe", sub.ID.String(), nil)
	return connect.NewResponse(&provav1.RemoveSlackSubscriptionResponse{}), nil
}

// DisconnectSlack implements SlackService.
func (s *Server) DisconnectSlack(ctx context.Context, _ *connect.Request[provav1.DisconnectSlackRequest]) (*connect.Response[provav1.DisconnectSlackResponse], error) {
	p := principal(ctx)
	if !isTeamAdmin(p) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only team admins can disconnect Slack"))
	}
	if s.o.Slack == nil {
		return nil, s.slackOff()
	}
	ws, err := s.st.GetSlackWorkspace(ctx, p.OrgID)
	if errors.Is(err, store.ErrNotFound) {
		return connect.NewResponse(&provav1.DisconnectSlackResponse{}), nil
	}
	if err != nil {
		return nil, storeErr(err, "slack workspace")
	}
	// Best effort: the token stops working at once; Slack keeps the app installed until a
	// workspace admin removes it.
	if tok, err := s.o.Slack.Open(ws.BotToken); err == nil {
		if err := s.o.Slack.Revoke(ctx, tok); err != nil && !slack.Revoked(err) {
			s.log.Warn("slack revoke", "err", err)
		}
	}
	if err := s.st.DeleteSlackWorkspace(ctx, p.OrgID); err != nil {
		return nil, storeErr(err, "slack workspace")
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "slack.disconnect", ws.TeamID, nil)
	return connect.NewResponse(&provav1.DisconnectSlackResponse{}), nil
}

// announce queues a Slack notification about a new proof or application; the worker
// finds who hears about it. Without a Slack app it does nothing.
func (s *Server) announce(ctx context.Context, kind string, id uuid.UUID, delay time.Duration) {
	if s.o.Slack == nil {
		return
	}
	org := principal(ctx).OrgID
	if err := s.st.Enqueue(ctx, store.JobSlackEvent, kind+":"+id.String(), store.SlackEvent{Org: org, Kind: kind, ID: id}, delay); err != nil {
		s.log.Warn("queue slack notification", "kind", kind, "err", err)
	}
}
