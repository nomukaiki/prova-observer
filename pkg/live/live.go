// Package live tells open web pages that what they show has changed (ADR 0025).
//
// Database triggers (migration 0011) send a notification on the Postgres channel
// prova_live whenever proofs, evidence, comments, pull requests, applications or agents
// change, carrying the team and a topic. A Hub listens on that channel with one connection
// per process and fans the topics out to the subscribers of that team, so every api process
// sees changes made by any other process (api, worker, a distribution's own code).
//
// Events carry only a topic, never ids or content: browsers reload through the regular,
// access-checked API.
package live

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Channel is the Postgres notification channel the triggers use.
const Channel = "prova_live"

// Topics.
const (
	TopicProofs   = "proofs"   // proofs, their steps, links and evidence
	TopicComments = "comments" // review comments
	TopicPulls    = "pulls"    // pull request title, state, head
	TopicApps     = "apps"     // applications, their repositories and members
	TopicAgents   = "agents"   // MCP clients
	// TopicAll asks subscribers to reload everything: the hub may have missed
	// notifications while it reconnected to the database.
	TopicAll = "*"
)

// Hub fans notifications out to subscribers by team. The zero value is not usable; call
// NewHub, then Run.
type Hub struct {
	pool *pgxpool.Pool
	log  *slog.Logger

	mu     sync.Mutex
	subs   map[uuid.UUID]map[*sub]struct{}
	closed bool
}

type sub struct {
	ch chan string
}

// NewHub returns a hub listening through pool.
func NewHub(pool *pgxpool.Pool, log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{pool: pool, log: log, subs: map[uuid.UUID]map[*sub]struct{}{}}
}

// Subscribe returns a channel receiving the team's topics and a function that ends the
// subscription. The channel is closed when the hub stops. A slow subscriber misses topics
// rather than blocking others; it is sent TopicAll once there is room again.
func (h *Hub) Subscribe(org uuid.UUID) (<-chan string, func()) {
	s := &sub{ch: make(chan string, 16)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(s.ch)
		return s.ch, func() {}
	}
	if h.subs[org] == nil {
		h.subs[org] = map[*sub]struct{}{}
	}
	h.subs[org][s] = struct{}{}
	var once sync.Once
	return s.ch, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if m := h.subs[org]; m != nil {
				if _, ok := m[s]; ok {
					delete(m, s)
					close(s.ch)
				}
				if len(m) == 0 {
					delete(h.subs, org)
				}
			}
		})
	}
}

// Publish sends topic to the team's subscribers. Run calls it for every notification;
// tests and distributions may call it directly.
func (h *Hub) Publish(org uuid.UUID, topic string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[org] {
		send(s, topic)
	}
}

func (h *Hub) publishAll(topic string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.subs {
		for s := range m {
			send(s, topic)
		}
	}
}

func send(s *sub, topic string) {
	select {
	case s.ch <- topic:
	default:
		// Full: drop the oldest topic so the subscriber still learns to reload everything.
		select {
		case <-s.ch:
		default:
		}
		select {
		case s.ch <- TopicAll:
		default:
		}
	}
}

// Run listens for notifications until ctx ends, reconnecting with backoff, then closes
// every subscription.
func (h *Hub) Run(ctx context.Context) {
	defer h.close()
	backoff := time.Second
	first := true
	for ctx.Err() == nil {
		err := h.listen(ctx, func() {
			backoff = time.Second
			if !first {
				h.publishAll(TopicAll) // notifications sent while we were away are lost
			}
			first = false
		})
		if ctx.Err() != nil {
			return
		}
		h.log.Warn("live: listening for changes", "err", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

type payload struct {
	Org   uuid.UUID `json:"o"`
	Topic string    `json:"t"`
}

func (h *Hub) listen(ctx context.Context, ready func()) error {
	conn, err := h.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// The connection carries LISTEN state: never hand it back to the pool.
	pc := conn.Hijack()
	defer pc.Close(context.Background())
	if _, err := pc.Exec(ctx, "LISTEN "+Channel); err != nil {
		return err
	}
	ready()
	for {
		n, err := pc.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var p payload
		if json.Unmarshal([]byte(n.Payload), &p) != nil || p.Org == uuid.Nil || p.Topic == "" {
			continue
		}
		h.Publish(p.Org, p.Topic)
	}
}

func (h *Hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for org, m := range h.subs {
		for s := range m {
			close(s.ch)
		}
		delete(h.subs, org)
	}
}
