package api_test

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/api"
	"github.com/nomukaiki/prova-observer/pkg/live"
)

// sseStream reads server-sent events ("event: x" + "data: y") from /api/events.
type sseStream struct {
	events chan [2]string
}

func (e *env) openEvents(t *testing.T, ctx context.Context, host, token string) *sseStream {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+"/api/events", nil)
	res, err := e.http(host, token).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("GET /api/events: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	s := &sseStream{events: make(chan [2]string, 16)}
	go func() {
		defer res.Body.Close()
		defer close(s.events)
		sc := bufio.NewScanner(res.Body)
		var ev, data string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "" && ev != "":
				s.events <- [2]string{ev, data}
				ev, data = "", ""
			}
		}
	}()
	return s
}

func (s *sseStream) next(t *testing.T, wait time.Duration) ([2]string, bool) {
	t.Helper()
	select {
	case ev, ok := <-s.events:
		return ev, ok
	case <-time.After(wait):
		return [2]string{}, false
	}
}

// Database changes reach the browsers of the same team only, as topics (ADR 0025).
func TestLiveEvents(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hub *live.Hub
	e := setup(t, func(o *api.Options) {
		hub = live.NewHub(o.Store.PG, nil)
		o.Live = hub
	})
	go hub.Run(ctx)

	s := e.openEvents(t, ctx, "a.test", e.agentA)
	if ev, ok := s.next(t, 5*time.Second); !ok || ev[0] != "hello" {
		t.Fatalf("first event = %v, want hello", ev)
	}
	time.Sleep(200 * time.Millisecond) // the hub's LISTEN is up once Run has connected

	// Another team's proof and bookkeeping-only updates send nothing.
	e.createProof(t, "b.test", e.agentB, "acme/other"+e.suffix)
	if _, err := e.st.PG.Exec(ctx, `UPDATE agents SET last_seen_at = now() WHERE org_id = $1`, e.orgA); err != nil {
		t.Fatal(err)
	}
	if ev, ok := s.next(t, time.Second); ok {
		t.Fatalf("team A got %v from team B's proof or a last-seen update", ev)
	}

	// A proof linked to a pull request: proofs; the pull request's state: pulls.
	p := e.createProof(t, "a.test", e.agentA, "acme/web"+e.suffix)
	ev, ok := s.next(t, 5*time.Second)
	if !ok || ev[0] != "change" || !strings.Contains(ev[1], `"proofs"`) {
		t.Fatalf("after creating a proof got %v, want a change with proofs", ev)
	}
	_ = p
	for { // drain whatever else creating the proof sent
		if _, ok := s.next(t, time.Second); !ok {
			break
		}
	}
	if _, err := e.st.PG.Exec(ctx, `UPDATE pull_requests SET state = 'merged' WHERE org_id = $1`, e.orgA); err != nil {
		t.Fatal(err)
	}
	ev, ok = s.next(t, 5*time.Second)
	if !ok || ev[1] != `{"topics":["pulls"]}` {
		t.Fatalf("after merging the pull request got %v, want a change with pulls", ev)
	}

	// Without a hub the endpoint answers 204, which tells EventSource to stop.
	e2 := setup(t)
	res, err := e2.http("a.test", e2.agentA).Get(e2.srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("without a hub: %d, want 204", res.StatusCode)
	}
}
