package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/slack"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Slack notifications (ADR 0026). A slack_event job (a new proof, a review, a comment, a new
// application) finds the subscriptions that get that notification and queues one slack_post
// job per channel or person, so a failure in one does not repeat the message to the others.

func (w *Worker) slackEvent(ctx context.Context, e store.SlackEvent) error {
	if w.o.Slack == nil {
		return nil
	}
	st := w.o.Store
	if _, err := st.GetSlackWorkspace(ctx, e.Org); errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	origin := w.publicURL(ctx, e.Org)
	var app store.App
	var text string
	var blocks []any
	// proofApp loads a live proof and its app; ok is false when there is nothing to send.
	proofApp := func(id uuid.UUID) (pr store.Proof, ok bool, err error) {
		pr, err = st.GetProof(ctx, e.Org, id)
		if errors.Is(err, store.ErrNotFound) {
			return pr, false, nil
		}
		if err != nil || pr.DeletedAt != nil || pr.App == "" {
			return pr, false, err
		}
		app, err = st.GetApp(ctx, e.Org, pr.App, "", store.Reader{All: true})
		if errors.Is(err, store.ErrNotFound) {
			return pr, false, nil
		}
		return pr, err == nil, err
	}
	notify := ""
	switch e.Kind {
	case store.SlackEventProof:
		notify = store.SlackNotifyProofs
		pr, ok, err := proofApp(e.ID)
		if !ok {
			return err
		}
		text, blocks = proofMessage(origin, app, pr)
	case store.SlackEventReview:
		notify = store.SlackNotifyReviews
		pr, ok, err := proofApp(e.ID)
		if !ok || pr.Review == "" || pr.Review == store.ReviewNone {
			return err
		}
		text, blocks = reviewMessage(origin, app, pr)
	case store.SlackEventComment:
		notify = store.SlackNotifyComments
		c, err := st.GetComment(ctx, e.Org, e.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		pr, ok, err := proofApp(c.ProofID)
		if !ok {
			return err
		}
		text, blocks = commentMessage(origin, app, pr, c)
	case store.SlackEventApp:
		notify = store.SlackNotifyApps
		var err error
		if app, err = st.GetApp(ctx, e.Org, e.ID.String(), "", store.Reader{All: true}); errors.Is(err, store.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		text, blocks = appMessage(origin, app)
	default:
		return nil
	}
	subApp := app.ID
	if e.Kind == store.SlackEventApp {
		subApp = uuid.Nil // the team's list
	}
	subs, err := st.ListSlackSubscriptions(ctx, e.Org, subApp)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(blocks)
	if err != nil {
		return err
	}
	for _, sub := range subs {
		if !slices.Contains(sub.Events, notify) {
			continue
		}
		target := sub.ChannelID
		if sub.UserID != uuid.Nil {
			// People hear only about what they can see, and only while in the team.
			role, err := st.Role(ctx, e.Org, sub.UserID)
			if err != nil {
				return err
			}
			if role == "" {
				continue
			}
			if role != store.RoleOwner {
				ar, err := st.AppRole(ctx, e.Org, app.Name, sub.UserID)
				if err != nil {
					return err
				}
				if ar == "" {
					continue
				}
			}
			target = sub.SlackUserID
		}
		key := fmt.Sprintf("%s:%s:%s", e.Kind, e.ID, sub.ID)
		if err := st.Enqueue(ctx, store.JobSlackPost, key, store.SlackPost{Org: e.Org, Subscription: sub.ID, Channel: target, Text: text, Blocks: raw}, 0); err != nil {
			return err
		}
	}
	return nil
}

// Slack errors worth retrying; any other error answer is final.
var slackTransient = map[string]bool{"ratelimited": true, "internal_error": true, "fatal_error": true, "service_unavailable": true, "request_timeout": true}

func (w *Worker) slackPost(ctx context.Context, m store.SlackPost) error {
	if w.o.Slack == nil {
		return nil
	}
	ws, err := w.o.Store.GetSlackWorkspace(ctx, m.Org)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// The subscription may have been removed since the event.
	if _, err := w.o.Store.GetSlackSubscription(ctx, m.Org, m.Subscription); errors.Is(err, store.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	tok, err := w.o.Slack.Open(ws.BotToken)
	if err != nil {
		w.log.Warn("slack: cannot open the workspace token; connect Slack again", "org", m.Org)
		return nil
	}
	err = w.o.Slack.Post(ctx, tok, slack.Message{Channel: m.Channel, Text: m.Text, Blocks: m.Blocks})
	code := slack.Code(err)
	switch {
	case err == nil:
		return nil
	case slack.Revoked(err):
		w.log.Warn("slack: the workspace no longer accepts Prova's token", "org", m.Org, "slack_team", ws.TeamID)
		return nil
	case code == "channel_not_found" || code == "is_archived":
		// The channel is gone: stop sending to it.
		w.log.Info("slack: channel gone, removing its subscriptions", "org", m.Org, "code", code)
		return w.o.Store.DeleteSlackChannel(ctx, m.Org, m.Channel)
	case code != "" && !slackTransient[code]:
		w.log.Warn("slack: message refused", "org", m.Org, "code", code)
		return nil
	}
	return err
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

var statusLabel = map[string]string{"draft": "Draft", "passed": "Passed", "failed": "Failed", "blocked": "Blocked"}

func proofMessage(origin string, app store.App, pr store.Proof) (string, []any) {
	link := fmt.Sprintf("%s/proofs/%s", origin, pr.ID)
	title := clip(pr.Title, 200)
	text := fmt.Sprintf("New proof in %s: %s", app.Name, title)
	body := fmt.Sprintf("*<%s|%s>*", link, slack.Escape(title))
	if s := clip(pr.Summary, 300); s != "" {
		body += "\n" + slack.Escape(s)
	}
	ctx := []string{fmt.Sprintf("New proof in *%s*", slack.Escape(app.Name))}
	if l := statusLabel[pr.Status]; l != "" {
		ctx = append(ctx, l)
	}
	if pr.AuthorName != "" {
		ctx = append(ctx, "by "+slack.Escape(pr.AuthorName))
	}
	for _, l := range pr.Links {
		if l.PRNumber > 0 && l.PRURL != "" {
			ctx = append(ctx, fmt.Sprintf("<%s|%s#%d>", l.PRURL, slack.Escape(l.Repository), l.PRNumber))
		} else if l.PRNumber > 0 {
			ctx = append(ctx, fmt.Sprintf("%s#%d", slack.Escape(l.Repository), l.PRNumber))
		}
	}
	return text, []any{
		map[string]any{"type": "context", "elements": []any{map[string]any{"type": "mrkdwn", "text": strings.Join(ctx, "  ·  ")}}},
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": body}},
		map[string]any{"type": "actions", "elements": []any{button("Open proof", link)}},
	}
}

var verdictText = map[string]string{
	store.ReviewApproved:         "approved",
	store.ReviewChangesRequested: "sent back for changes",
	store.ReviewRejected:         "rejected",
}

func reviewMessage(origin string, app store.App, pr store.Proof) (string, []any) {
	link := fmt.Sprintf("%s/proofs/%s", origin, pr.ID)
	verdict := verdictText[pr.Review]
	if verdict == "" {
		verdict = "reviewed"
	}
	title := clip(pr.Title, 200)
	who := pr.ReviewerName
	if who == "" {
		who = "Someone"
	}
	text := fmt.Sprintf("%s %s a proof in %s: %s", who, verdict, app.Name, title)
	body := fmt.Sprintf("*%s* %s *<%s|%s>*", slack.Escape(who), verdict, link, slack.Escape(title))
	if n := clip(pr.ReviewNote, 500); n != "" {
		body += "\n>" + strings.ReplaceAll(slack.Escape(n), "\n", "\n>")
	}
	return text, []any{
		map[string]any{"type": "context", "elements": []any{map[string]any{"type": "mrkdwn", "text": fmt.Sprintf("Review in *%s*", slack.Escape(app.Name))}}},
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": body}},
		map[string]any{"type": "actions", "elements": []any{button("Open proof", link)}},
	}
}

func commentMessage(origin string, app store.App, pr store.Proof, c store.Comment) (string, []any) {
	link := fmt.Sprintf("%s/proofs/%s", origin, pr.ID)
	title := clip(pr.Title, 200)
	who := c.AuthorName
	if who == "" {
		who = "Someone"
	}
	verb := "commented on"
	if c.ParentID != uuid.Nil {
		verb = "replied on"
	}
	text := fmt.Sprintf("%s %s %s: %s", who, verb, title, clip(c.Body, 200))
	body := fmt.Sprintf("*%s* %s *<%s|%s>*\n>%s", slack.Escape(who), verb, link, slack.Escape(title),
		strings.ReplaceAll(slack.Escape(clip(c.Body, 500)), "\n", "\n>"))
	return text, []any{
		map[string]any{"type": "context", "elements": []any{map[string]any{"type": "mrkdwn", "text": fmt.Sprintf("Comment in *%s*", slack.Escape(app.Name))}}},
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": body}},
		map[string]any{"type": "actions", "elements": []any{button("Open proof", link)}},
	}
}

func appMessage(origin string, app store.App) (string, []any) {
	link := fmt.Sprintf("%s/apps/%s", origin, app.ID)
	text := "New application in Prova: " + app.Name
	body := fmt.Sprintf("*<%s|%s>* was added to Prova.", link, slack.Escape(app.Name))
	if d := clip(app.Description, 300); d != "" {
		body += "\n" + slack.Escape(d)
	}
	return text, []any{
		map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": body}},
		map[string]any{"type": "actions", "elements": []any{button("Open application", link)}},
	}
}

func button(label, url string) map[string]any {
	return map[string]any{"type": "button", "text": map[string]any{"type": "plain_text", "text": label}, "url": url}
}
