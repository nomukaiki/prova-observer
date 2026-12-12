package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/auth"
)

// Live updates (ADR 0025): GET /api/events is a server-sent event stream telling the
// browser which kinds of data changed in its team, so open pages reload them.
//
//	event: hello              sent on every (re)connection; reload everything after a gap
//	event: change
//	data: {"topics":["pulls"]}
//
// Topics within eventsBatch are sent together. A comment line every eventsPing keeps
// proxies from closing an idle stream. Streams end after eventsMaxAge, so revoked sessions
// stop receiving topics; EventSource reconnects by itself after eventsRetry.
var (
	eventsBatch  = 300 * time.Millisecond
	eventsPing   = 25 * time.Second
	eventsMaxAge = 15 * time.Minute
)

const eventsRetry = 3 * time.Second

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	p := auth.From(r.Context())
	if p == nil {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	if !p.Can(auth.ScopeProofsRead) {
		http.Error(w, "this needs the "+auth.ScopeProofsRead+" scope", http.StatusForbidden)
		return
	}
	if s.o.Live == nil {
		// No hub: tell EventSource not to retry (it gives up on 204).
		w.WriteHeader(http.StatusNoContent)
		return
	}
	rc := http.NewResponseController(w)
	ch, unsubscribe := s.o.Live.Subscribe(p.OrgID)
	defer unsubscribe()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx and similar proxies: do not buffer
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprintf(w, "retry: %d\nevent: hello\ndata: {}\n\n", eventsRetry.Milliseconds()); err != nil {
		return
	}
	if rc.Flush() != nil {
		return
	}

	ping := time.NewTicker(eventsPing)
	defer ping.Stop()
	maxAge := time.NewTimer(eventsMaxAge)
	defer maxAge.Stop()
	for {
		var write string
		select {
		case <-r.Context().Done():
			return
		case <-maxAge.C:
			return
		case <-ping.C:
			write = ": ping\n\n"
		case t, ok := <-ch:
			if !ok {
				return // hub stopped (shutdown)
			}
			topics := map[string]bool{t: true}
			batch := time.NewTimer(eventsBatch)
		collect:
			for {
				select {
				case t, ok := <-ch:
					if !ok {
						break collect
					}
					topics[t] = true
				case <-batch.C:
					break collect
				case <-r.Context().Done():
					batch.Stop()
					return
				}
			}
			batch.Stop()
			list := make([]string, 0, len(topics))
			for t := range topics {
				list = append(list, t)
			}
			b, _ := json.Marshal(map[string][]string{"topics": list})
			write = "event: change\ndata: " + string(b) + "\n\n"
		}
		if _, err := w.Write([]byte(write)); err != nil {
			return
		}
		if rc.Flush() != nil {
			return
		}
	}
}
