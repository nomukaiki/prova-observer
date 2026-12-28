package worker

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/github"
)

func TestMissedDeliveries(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	pr := func(id int64, guid string, status int, age time.Duration, again bool) github.Delivery {
		return github.Delivery{ID: id, GUID: guid, StatusCode: status, DeliveredAt: ago(age), Event: "pull_request", Redelivery: again}
	}
	inst := func(id int64, guid, action string, status int, age time.Duration) github.Delivery {
		return github.Delivery{ID: id, GUID: guid, Action: action, StatusCode: status, DeliveredAt: ago(age), Event: "installation", InstallationID: 5}
	}
	for name, c := range map[string]struct {
		list []github.Delivery // newest first
		want []int64
	}{
		"accepted":                     {[]github.Delivery{pr(1, "a", 204, time.Hour, false)}, nil},
		"refused and unreachable":      {[]github.Delivery{pr(2, "b", 0, time.Hour, false), pr(1, "a", 502, time.Hour, false)}, []int64{1, 2}},
		"accepted the second time":     {[]github.Delivery{pr(2, "a", 204, time.Minute, true), pr(1, "a", 502, time.Hour, false)}, nil},
		"failed again":                 {[]github.Delivery{pr(2, "a", 503, time.Minute, true), pr(1, "a", 502, time.Hour, false)}, []int64{1}},
		"just sent again":              {[]github.Delivery{pr(2, "a", 0, time.Second, true), pr(1, "a", 502, time.Hour, false)}, nil},
		"given up":                     {[]github.Delivery{pr(4, "a", 502, 2*time.Minute, true), pr(3, "a", 502, 3*time.Minute, true), pr(2, "a", 502, 4*time.Minute, true), pr(1, "a", 502, time.Hour, false)}, nil},
		"earlier attempts not listed":  {[]github.Delivery{pr(4, "a", 502, 2*time.Minute, true)}, nil},
		"an event Prova ignores":       {[]github.Delivery{{ID: 1, GUID: "a", StatusCode: 502, DeliveredAt: ago(time.Hour), Event: "check_suite"}}, nil},
		"suspend before its unsuspend": {[]github.Delivery{inst(2, "b", "unsuspend", 204, time.Minute), inst(1, "a", "suspend", 502, time.Hour)}, nil},
		"last installation event":      {[]github.Delivery{inst(2, "b", "suspend", 502, time.Minute), inst(1, "a", "created", 204, time.Hour)}, []int64{2}},
	} {
		var got []int64
		for _, d := range missedDeliveries(c.list, now) {
			got = append(got, d.ID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: redelivers %v, want %v", name, got, c.want)
		}
	}
}

// TestRedeliver: the worker finds a refused event on GitHub's second page, has it sent again
// once, and leaves it alone when that worked.
func TestRedeliver(t *testing.T) {
	now := time.Now().UTC()
	event := func(id int, guid string, status int, age time.Duration, again bool) map[string]any {
		return map[string]any{"id": id, "guid": guid, "event": "pull_request", "status_code": status, "redelivery": again, "delivered_at": now.Add(-age)}
	}
	first := []map[string]any{event(9, "ok", 204, time.Minute, false)}
	var sent []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
			t.Errorf("%s without the App's token", r.URL.Path)
		}
		switch {
		case r.Method == http.MethodPost:
			sent = append(sent, r.URL.Path)
			first = append([]map[string]any{event(10, "missed", 204, 31*time.Second, true)}, first...)
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, "{}")
		case r.URL.Query().Get("cursor") == "v1_2":
			_ = json.NewEncoder(w).Encode([]map[string]any{event(1, "missed", 502, 3*time.Hour, false), event(0, "too old", 502, 80*time.Hour, false)})
		default:
			w.Header().Set("Link", `<`+srv.URL+`/app/hook/deliveries?per_page=100&cursor=v1_2>; rel="next"`)
			_ = json.NewEncoder(w).Encode(first)
		}
	}))
	defer srv.Close()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	app := &github.App{ID: 42, Key: key, APIURL: srv.URL, HTTP: srv.Client()}

	w := New(Options{GitHub: app})
	w.Redeliver(context.Background())
	if want := []string{"/app/hook/deliveries/1/attempts"}; !slices.Equal(sent, want) {
		t.Fatalf("sent again %v, want %v", sent, want)
	}
	w.Redeliver(context.Background())
	New(Options{GitHub: app}).Redeliver(context.Background()) // a restart looks three days back
	if len(sent) != 1 {
		t.Fatalf("sent again after it was accepted: %v", sent)
	}
	New(Options{}).Redeliver(context.Background()) // no App: nothing to do
}
