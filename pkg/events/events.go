// Package events delivers what happens to proofs to agents that subscribed through MCP
// (ADR 0051): the event types and their payloads, subscription ids and cursors, and the
// Dispatcher that posts events to subscribers' callback URLs, signed as Standard Webhooks.
//
// Events carry ids and states, never titles, notes or comment text: those are written by
// others, and the agent reads them through the API, which checks its access again.
package events

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Names lists the event types.
var Names = []string{store.EventProofReviewed, store.EventProofReady, store.EventCommentCreated}

// Known reports whether name is an event type.
func Known(name string) bool { return slices.Contains(Names, name) }

// PullRequest is a pull request an event's proof is linked to.
type PullRequest struct {
	Repository string `json:"repository"`
	Number     int    `json:"number"`
}

// Data is an event's payload.
type Data struct {
	ProofID      string        `json:"proof_id"`
	URL          string        `json:"url"`
	Status       string        `json:"status"`
	Application  string        `json:"application,omitempty"`
	PullRequests []PullRequest `json:"pull_requests"`
	// ByKind says what caused the event: user, agent, ci or token.
	ByKind string `json:"by_kind"`
	// Verdict is set on proof.reviewed: approved, changes_requested or rejected.
	Verdict string `json:"verdict,omitempty"`
	// CommentID, ThreadID and Severity are set on comment.created.
	CommentID string `json:"comment_id,omitempty"`
	ThreadID  string `json:"thread_id,omitempty"`
	Severity  string `json:"severity,omitempty"`
}

// DataOf returns what a subscriber is told about e; origin is the team's address.
func DataOf(e store.ProofEvent, origin string) Data {
	d := Data{ProofID: e.ProofID.String(), URL: origin + "/proofs/" + e.ProofID.String(), Status: e.ProofStatus, Application: e.App,
		PullRequests: []PullRequest{}, ByKind: e.ActorKind, Verdict: e.Verdict, Severity: e.Severity}
	if e.CommentID != uuid.Nil {
		d.CommentID, d.ThreadID = e.CommentID.String(), e.ThreadID.String()
		d.URL += "?comment=" + d.CommentID
	}
	for _, l := range e.Links {
		if l.PRNumber > 0 {
			d.PullRequests = append(d.PullRequests, PullRequest{Repository: l.Repository, Number: l.PRNumber})
		}
	}
	return d
}

func digest(parts ...string) string {
	b, _ := json.Marshal(parts) // unambiguous, unlike joining
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

func filterKey(f store.EventFilter) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// SubscriptionID identifies a webhook subscription by what makes it one: who subscribed,
// where it delivers and what it listens for.
func SubscriptionID(agent uuid.UUID, url, name string, f store.EventFilter) string {
	return "sub_" + digest(agent.String(), url, name, filterKey(f))
}

// EventID is an event's id within a subscription. It does not change on retries, on replays
// or between delivery modes, and differs between subscriptions, so it also serves as the
// message id (webhook-id): the extension wants that unique per message, and ChatGPT expects
// the two to be equal.
func EventID(agent uuid.UUID, name string, f store.EventFilter, event uuid.UUID) string {
	return "evt_" + digest(agent.String(), name, filterKey(f), event.String())
}

const cursorPrefix = "1."

// Cursor is the opaque position after event number seq.
func Cursor(seq int64) string { return cursorPrefix + strconv.FormatInt(seq, 36) }

// ParseCursor reads a Cursor; "" is nil, meaning now.
func ParseCursor(s string) (*int64, error) {
	if s == "" {
		return nil, nil
	}
	v, ok := strings.CutPrefix(s, cursorPrefix)
	n, err := strconv.ParseInt(v, 36, 64)
	if !ok || err != nil || n < 0 {
		return nil, errors.New("cursor is not one this server gave out")
	}
	return &n, nil
}

// ParseSecret checks a subscriber's signing secret (whsec_ and the base64 of 24 to 64 bytes)
// and returns its bytes.
func ParseSecret(s string) ([]byte, error) {
	v, ok := strings.CutPrefix(s, "whsec_")
	if ok {
		if b, err := base64.StdEncoding.Strict().DecodeString(v); err == nil && len(b) >= 24 && len(b) <= 64 {
			return b, nil
		}
	}
	return nil, errors.New("delivery.secret must be whsec_ followed by the base64 of 24 to 64 random bytes")
}

// Lifetimes of webhook subscriptions.
const (
	MinTTL     = 5 * time.Minute
	DefaultTTL = time.Hour
	MaxTTL     = 24 * time.Hour
)

// GrantTTL returns the lifetime granted for a suggested one; 0 means no suggestion.
func GrantTTL(suggested time.Duration) time.Duration {
	if suggested <= 0 {
		return DefaultTTL
	}
	return min(max(suggested, MinTTL), MaxTTL)
}
