package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Delivery is one attempt by GitHub to send the App an event. Attempts to send the same
// event share a GUID.
type Delivery struct {
	ID             int64     `json:"id"`
	GUID           string    `json:"guid"`
	DeliveredAt    time.Time `json:"delivered_at"`
	Redelivery     bool      `json:"redelivery"`  // not GitHub's own first attempt
	StatusCode     int       `json:"status_code"` // 0 when there was no answer
	Event          string    `json:"event"`
	Action         string    `json:"action"`
	InstallationID int64     `json:"installation_id"`
}

// OK reports whether the App's webhook accepted the delivery.
func (d Delivery) OK() bool { return d.StatusCode >= 200 && d.StatusCode < 400 }

// maxDeliveryPages bounds Deliveries, at 100 deliveries a page.
const maxDeliveryPages = 50

// Deliveries lists the App's webhook deliveries since a time, newest first.
func (a *App) Deliveries(ctx context.Context, since time.Time) ([]Delivery, error) {
	j, err := a.jwt()
	if err != nil {
		return nil, err
	}
	var all []Delivery
	cursor := ""
	for range maxDeliveryPages {
		path := "/app/hook/deliveries?per_page=100"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var page []Delivery
		h, err := a.send(ctx, http.MethodGet, path, j, nil, &page)
		if err != nil {
			return nil, err
		}
		for _, d := range page {
			if d.DeliveredAt.Before(since) {
				return all, nil
			}
			all = append(all, d)
		}
		if cursor = nextCursor(h.Get("Link")); cursor == "" {
			break
		}
	}
	return all, nil
}

// nextCursor returns the cursor of the rel="next" address in a Link header, or "".
func nextCursor(link string) string {
	for _, part := range strings.Split(link, ",") {
		addr, params, ok := strings.Cut(strings.TrimSpace(part), ">")
		if !ok || !strings.Contains(params, `rel="next"`) {
			continue
		}
		if u, err := url.Parse(strings.TrimPrefix(addr, "<")); err == nil {
			return u.Query().Get("cursor")
		}
	}
	return ""
}

// Redeliver has GitHub send a delivery's event again.
func (a *App) Redeliver(ctx context.Context, id int64) error {
	j, err := a.jwt()
	if err != nil {
		return err
	}
	return a.do(ctx, http.MethodPost, fmt.Sprintf("/app/hook/deliveries/%d/attempts", id), j, nil, nil)
}
