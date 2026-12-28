package worker

import (
	"context"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/github"
)

const (
	// redeliverAfterStart lets the api and the proxy come up too: the worker often starts
	// first in an upgrade, which is when events get lost.
	redeliverAfterStart = time.Minute
	redeliverInterval   = 10 * time.Minute
	// redeliverFirst is how far back the first look goes, for a deployment that was down;
	// redeliverOverlap is how far later looks reach before the previous one, so that they
	// still see an event's earlier attempts.
	redeliverFirst   = 72 * time.Hour
	redeliverOverlap = time.Hour
	// redeliverSettle leaves alone deliveries that may still be under way.
	redeliverSettle = 30 * time.Second
	// maxAttempts counts GitHub's own first attempt.
	maxAttempts = 4
	// maxRedeliveries bounds one look; the next one goes on.
	maxRedeliveries = 100
)

// Redeliver has GitHub send again the App events that this deployment could not receive,
// such as during an upgrade: GitHub does not retry them by itself (ADR 0060).
func (w *Worker) Redeliver(ctx context.Context) {
	if w.o.GitHub == nil {
		return
	}
	now := time.Now()
	since := now.Add(-redeliverFirst)
	if !w.redelivered.IsZero() {
		since = w.redelivered.Add(-redeliverOverlap)
	}
	list, err := w.o.GitHub.Deliveries(ctx, since)
	if err != nil {
		w.log.Warn("list webhook deliveries", "err", err)
		return
	}
	missed := missedDeliveries(list, now)
	more := len(missed) > maxRedeliveries
	if more {
		missed = missed[:maxRedeliveries]
	}
	sent := 0
	for _, d := range missed {
		if err := w.o.GitHub.Redeliver(ctx, d.ID); err != nil {
			w.log.Warn("redeliver webhook", "guid", d.GUID, "event", d.Event, "err", err)
			continue
		}
		sent++
	}
	if len(missed) > 0 {
		w.log.Info("asked GitHub to send missed events again", "missed", len(missed), "sent", sent)
	}
	if !more { // otherwise the next look covers the same time again
		w.redelivered = now
	}
}

// missedDeliveries returns one delivery for each event that was never accepted, oldest
// first. list is newest first, as GitHub returns it.
func missedDeliveries(list []github.Delivery, now time.Time) []github.Delivery {
	attempts := map[string]int{}
	// first: the list reaches back to GitHub's own attempt, so attempts counts them all.
	first := map[string]bool{}
	accepted := map[string]bool{}
	pending := map[string]bool{}
	// superseded: a later installation event of the same installation got through. Sending
	// an earlier "suspend" after its "unsuspend" would disconnect the installation.
	superseded := map[string]bool{}
	installationSeen := map[int64]bool{}
	for _, d := range list {
		attempts[d.GUID]++
		first[d.GUID] = first[d.GUID] || !d.Redelivery
		accepted[d.GUID] = accepted[d.GUID] || d.OK()
		pending[d.GUID] = pending[d.GUID] || now.Sub(d.DeliveredAt) < redeliverSettle
		if d.Event == "installation" {
			superseded[d.GUID] = superseded[d.GUID] || installationSeen[d.InstallationID]
			if d.OK() {
				installationSeen[d.InstallationID] = true
			}
		}
	}
	var out []github.Delivery
	done := map[string]bool{}
	for i := len(list) - 1; i >= 0; i-- {
		d := list[i]
		if done[d.GUID] || !first[d.GUID] || accepted[d.GUID] || pending[d.GUID] || superseded[d.GUID] || attempts[d.GUID] >= maxAttempts {
			continue
		}
		switch d.Event {
		case "installation", "installation_repositories", "pull_request":
			done[d.GUID] = true
			out = append(out, d)
		}
		// Prova does nothing with other events, such as check_suite.
	}
	return out
}
