package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/monitoring"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// Options configures a Dispatcher.
type Options struct {
	Store *store.Store
	// SigningKey is the deployment's PROVA_SIGNING_KEY; subscribers' secrets are sealed with a
	// key derived from it.
	SigningKey []byte
	// PublicURL is the origin of links in events.
	PublicURL string
	// PublicURLFor returns a team's origin (prova-cloud subdomains). Nil means PublicURL.
	PublicURLFor func(ctx context.Context, org uuid.UUID) string
	// AllowPrivateCallbacks accepts http:// and private callback addresses. Local development
	// and tests only: elsewhere it lets agents reach internal services.
	AllowPrivateCallbacks bool
	// Interval is how often new events are looked for (default 1 second).
	Interval time.Duration
	Logger   *slog.Logger
}

// Dispatcher posts events to webhook subscribers. Every api process may run one: they share
// the work through Postgres.
type Dispatcher struct {
	o      Options
	st     *store.Store
	sealer *monitoring.Sealer
	http   *http.Client
	log    *slog.Logger

	mu sync.Mutex
	// busy counts deliveries under way per team, so slow callbacks of one team never take
	// every slot.
	busy map[uuid.UUID]int
	// checks are recent callback verifications per host.
	checks map[string][]time.Time
	slots  chan struct{}
	wg     sync.WaitGroup
}

const (
	callTimeout  = 10 * time.Second
	maxParallel  = 32
	maxPerTeam   = 4
	leaseTime    = time.Minute
	leaseWork    = 30 * time.Second // then the lease has room for one more call
	sweepEvery   = 5 * time.Second
	cleanupEvery = 10 * time.Minute
	checksPerMin = 20
)

// retryAfter is the wait before each further attempt; after the last one the event is given
// up on.
var retryAfter = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 8 * time.Minute}

// Suspension: at least this many failures in a row, over at least this long.
const (
	suspendFailures = 10
	suspendAfter    = time.Hour
)

// NewDispatcher returns a Dispatcher; call Run to deliver events.
func NewDispatcher(o Options) (*Dispatcher, error) {
	if o.Store == nil || o.PublicURL == "" {
		return nil, errors.New("events: Store and PublicURL are required")
	}
	if len(o.SigningKey) < 32 {
		return nil, errors.New("events: SigningKey must be at least 32 bytes")
	}
	if o.Interval <= 0 {
		o.Interval = time.Second
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	hc := monitoring.PublicOnlyClient(callTimeout)
	if o.AllowPrivateCallbacks {
		hc = &http.Client{Timeout: callTimeout, CheckRedirect: hc.CheckRedirect}
	}
	return &Dispatcher{o: o, st: o.Store, sealer: monitoring.NewSealer(append([]byte("events\x00"), o.SigningKey...)), http: hc, log: o.Logger,
		busy: map[uuid.UUID]int{}, checks: map[string][]time.Time{}, slots: make(chan struct{}, maxParallel)}, nil
}

// Seal encrypts a subscriber's secret for storage.
func (d *Dispatcher) Seal(secret string) ([]byte, error) { return d.sealer.Seal(secret) }

// SameSecret reports whether sealed holds secret.
func (d *Dispatcher) SameSecret(sealed []byte, secret string) bool {
	s, err := d.sealer.Open(sealed)
	return err == nil && subtle.ConstantTimeCompare([]byte(s), []byte(secret)) == 1
}

// CheckURL refuses callback URLs that are not plain https URLs. Whether the address is public
// is checked on every connection.
func (d *Dispatcher) CheckURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || len(s) > 2000 {
		return errors.New("delivery.url must be an absolute https URL")
	}
	if u.Scheme != "https" && !(d.o.AllowPrivateCallbacks && u.Scheme == "http") {
		return errors.New("delivery.url must start with https://")
	}
	if u.User != nil || u.Fragment != "" {
		return errors.New("delivery.url must not carry credentials or a fragment")
	}
	return nil
}

// CallbackError says why a callback did not accept a request, as one of the extension's
// categories and never with anything the callback answered.
type CallbackError struct {
	Reason string
	// final: sending the same message again will not help.
	final bool
}

func (e *CallbackError) Error() string { return "the callback URL failed: " + e.Reason }

// ErrTooManyChecks means the callback's host was asked to verify too often.
var ErrTooManyChecks = errors.New("too many subscriptions for this callback host in the last minute; try again shortly")

// Verify asks the callback to echo a challenge, which shows that it wants events from this
// subscription (anti-flooding). It returns a *CallbackError when it does not.
func (d *Dispatcher) Verify(ctx context.Context, subscription, callback, secret string) error {
	u, err := url.Parse(callback)
	if err != nil {
		return err
	}
	if !d.allowCheck(strings.ToLower(u.Hostname())) {
		return ErrTooManyChecks
	}
	challenge := randomID("")
	body, _ := json.Marshal(map[string]string{"type": "verification", "challenge": challenge})
	answer, err := d.post(ctx, callback, subscription, randomID("msg_verification_"), body, []string{secret})
	if err != nil {
		return err
	}
	var got struct {
		Challenge string `json:"challenge"`
	}
	if json.Unmarshal(answer, &got) != nil || subtle.ConstantTimeCompare([]byte(got.Challenge), []byte(challenge)) != 1 {
		return &CallbackError{Reason: "challenge_failed"}
	}
	return nil
}

func (d *Dispatcher) allowCheck(host string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for h, times := range d.checks {
		for len(times) > 0 && now.Sub(times[0]) > time.Minute {
			times = times[1:]
		}
		if len(times) == 0 {
			delete(d.checks, h)
		} else {
			d.checks[h] = times
		}
	}
	if len(d.checks[host]) >= checksPerMin {
		return false
	}
	d.checks[host] = append(d.checks[host], now)
	return true
}

func randomID(prefix string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// sign returns the webhook-signature header: one Standard Webhooks v1 signature per secret.
func sign(secrets []string, id, timestamp string, body []byte) (string, error) {
	var sigs []string
	for _, s := range secrets {
		key, err := ParseSecret(s)
		if err != nil {
			return "", err
		}
		m := hmac.New(sha256.New, key)
		m.Write([]byte(id + "." + timestamp + "."))
		m.Write(body)
		sigs = append(sigs, "v1,"+base64.StdEncoding.EncodeToString(m.Sum(nil)))
	}
	return strings.Join(sigs, " "), nil
}

// post sends a signed message and returns the start of a 2xx answer. Failures of the callback
// are *CallbackError.
func (d *Dispatcher) post(ctx context.Context, callback, subscription, id string, body []byte, secrets []string) ([]byte, error) {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	sig, err := sign(secrets, id, now, body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, callback, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Prova-Events")
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", now)
	req.Header.Set("webhook-signature", sig)
	req.Header.Set("X-MCP-Subscription-Id", subscription)
	resp, err := d.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err() // our own shutdown, or the subscriber hung up
		}
		return nil, &CallbackError{Reason: connectionReason(err)}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return b, nil
	case resp.StatusCode >= 500:
		return nil, &CallbackError{Reason: "http_5xx"}
	}
	return nil, &CallbackError{Reason: "http_4xx", final: resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusRequestEntityTooLarge}
}

func connectionReason(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	var verify *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	var host x509.HostnameError
	var authority x509.UnknownAuthorityError
	if errors.As(err, &verify) || errors.As(err, &record) || errors.As(err, &alert) || errors.As(err, &host) || errors.As(err, &authority) {
		return "tls_error"
	}
	return "connection_refused"
}

// Run delivers events until ctx ends.
func (d *Dispatcher) Run(ctx context.Context) {
	tick := time.NewTicker(d.o.Interval)
	defer tick.Stop()
	defer d.wg.Wait()
	var swept, cleaned time.Time
	for {
		if time.Since(swept) >= sweepEvery {
			swept = time.Now()
			d.report(ctx, "end subscriptions", d.Sweep(ctx))
		}
		if time.Since(cleaned) >= cleanupEvery {
			cleaned = time.Now()
			d.report(ctx, "clean up", d.st.CleanupEvents(ctx))
		}
		_, err := d.st.QueueEventDeliveries(ctx, 200)
		d.report(ctx, "queue", err)
		d.report(ctx, "deliver", d.start(ctx))
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (d *Dispatcher) report(ctx context.Context, what string, err error) {
	if err != nil && ctx.Err() == nil {
		d.log.Warn("events: "+what, "err", err)
	}
}

// Sweep ends subscriptions that may no longer receive events and tells their subscribers.
func (d *Dispatcher) Sweep(ctx context.Context) error {
	ended, err := d.st.EndedEventSubscriptions(ctx, 50)
	for _, sub := range ended {
		d.log.Info("events: subscription ended", "subscription", sub.ID, "team", sub.OrgID)
		select {
		case d.slots <- struct{}{}:
		default:
			continue // busy: this notice is a courtesy
		}
		d.wg.Go(func() {
			defer func() { <-d.slots }()
			body, _ := json.Marshal(map[string]any{"type": "terminated",
				"error": map[string]any{"code": -32024, "message": "Forbidden", "data": map[string]string{"reason": "Access revoked"}}})
			if secrets, err := d.secrets(sub); err == nil {
				_, _ = d.post(ctx, sub.URL, sub.ID, randomID("msg_terminated_"), body, secrets)
			}
		})
	}
	return err
}

// start hands subscriptions with deliveries due to free slots.
func (d *Dispatcher) start(ctx context.Context) error {
	free := cap(d.slots) - len(d.slots)
	if free == 0 {
		return nil
	}
	ids, orgs, err := d.st.DueEventSubscriptions(ctx, 10*maxParallel)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if free == 0 {
			break
		}
		org := orgs[i]
		d.mu.Lock()
		full := d.busy[org] >= maxPerTeam
		if !full {
			d.busy[org]++
		}
		d.mu.Unlock()
		if full {
			continue
		}
		free--
		d.slots <- struct{}{}
		d.wg.Go(func() {
			defer func() {
				d.mu.Lock()
				if d.busy[org]--; d.busy[org] == 0 {
					delete(d.busy, org)
				}
				d.mu.Unlock()
				<-d.slots
			}()
			d.report(ctx, "deliver", d.deliver(ctx, id))
		})
	}
	return nil
}

// Flush queues and delivers everything due now and returns when it is done (tests).
func (d *Dispatcher) Flush(ctx context.Context) error {
	for range 20 { // subscriptions that ended but were not swept yet never move
		n, err := d.st.QueueEventDeliveries(ctx, 200)
		if err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	if err := d.start(ctx); err != nil {
		return err
	}
	d.wg.Wait()
	return nil
}

func (d *Dispatcher) secrets(sub store.EventSubscription) ([]string, error) {
	s, err := d.sealer.Open(sub.SecretSealed)
	if err != nil {
		return nil, err
	}
	out := []string{s}
	if sub.OldSecretUntil != nil && time.Now().Before(*sub.OldSecretUntil) {
		if old, err := d.sealer.Open(sub.OldSecretSealed); err == nil {
			out = append(out, old)
		}
	}
	return out, nil
}

// deliver sends a subscription's due events in order. A failed one is tried again later and
// does not hold back the ones after it.
func (d *Dispatcher) deliver(ctx context.Context, id string) error {
	started := time.Now()
	for {
		// Claimed again for each event, so a subscription that lost access in between stops.
		sub, err := d.st.ClaimEventSubscription(ctx, id, leaseTime)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		more, err := d.deliverNext(ctx, sub)
		if rerr := d.st.ReleaseEventSubscription(context.WithoutCancel(ctx), id); err == nil {
			err = rerr
		}
		if err != nil || !more || time.Since(started) > leaseWork {
			return err
		}
	}
}

func (d *Dispatcher) deliverNext(ctx context.Context, sub store.EventSubscription) (more bool, err error) {
	next, err := d.st.NextEventDelivery(ctx, sub.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Read again with what the agent may see now: the proof may be restricted or in the trash.
	list, err := d.st.ListEvents(ctx, store.EventQuery{Org: sub.OrgID, Agent: sub.AgentID, Reader: sub.Reader, Name: sub.Name, Filter: sub.Filter, After: next.Seq - 1, To: next.Seq, Limit: 1})
	if err != nil {
		return false, err
	}
	if len(list) == 0 {
		return true, d.st.FinishEventDelivery(ctx, sub.ID, next.Seq)
	}
	secrets, err := d.secrets(sub)
	if err != nil {
		// Sealed with another signing key: the subscriber's next refresh brings the secret again.
		return false, errors.Join(err, d.st.RetryEventDelivery(ctx, sub.ID, next.Seq, time.Minute))
	}
	watermark, err := d.st.EventWatermark(ctx, sub.ID, next.Seq)
	if err != nil {
		return false, err
	}
	e := list[0]
	eventID := EventID(sub.AgentID, sub.Name, sub.Filter, e.ID)
	body, err := json.Marshal(Occurrence{EventID: eventID, Name: e.Name, Timestamp: e.CreatedAt.UTC(), Data: DataOf(e, d.origin(ctx, sub.OrgID)), Cursor: Cursor(watermark)})
	if err != nil {
		return false, err
	}
	_, err = d.post(ctx, sub.URL, sub.ID, eventID, body, secrets)
	var ce *CallbackError
	switch {
	case err == nil:
		if err := d.st.FinishEventDelivery(ctx, sub.ID, next.Seq); err != nil {
			return false, err
		}
		return true, d.st.RecordEventAttempt(ctx, sub.ID, "", 0, 0)
	case !errors.As(err, &ce):
		return false, err
	case ce.final: // the callback answered and does not want this one
		return true, d.st.FinishEventDelivery(ctx, sub.ID, next.Seq)
	case next.Attempts >= len(retryAfter):
		err = d.st.FinishEventDelivery(ctx, sub.ID, next.Seq)
	default:
		err = d.st.RetryEventDelivery(ctx, sub.ID, next.Seq, retryAfter[next.Attempts])
	}
	return true, errors.Join(err, d.st.RecordEventAttempt(ctx, sub.ID, ce.Reason, suspendFailures, suspendAfter))
}

func (d *Dispatcher) origin(ctx context.Context, org uuid.UUID) string {
	if d.o.PublicURLFor != nil {
		if u := d.o.PublicURLFor(ctx, org); u != "" {
			return strings.TrimSuffix(u, "/")
		}
	}
	return strings.TrimSuffix(d.o.PublicURL, "/")
}

// Occurrence is one event as the extension puts it on the wire.
type Occurrence struct {
	EventID   string    `json:"eventId"`
	Name      string    `json:"name"`
	Timestamp time.Time `json:"timestamp"`
	Data      any       `json:"data"`
	Cursor    string    `json:"cursor,omitempty"`
}
