package events

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nomukaiki/prova-observer/pkg/store"
)

func TestPublicCallbacksOnly(t *testing.T) {
	d, err := NewDispatcher(Options{Store: &store.Store{}, SigningKey: make([]byte, 32), PublicURL: "https://p.example"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"http://example.com/", "//example.com", "https://", "https://a:b@example.com/", "https://example.com/#x", "file:///etc/passwd"} {
		if d.CheckURL(u) == nil {
			t.Errorf("accepted %s", u)
		}
	}
	if err := d.CheckURL("https://example.com/cb?x=1"); err != nil {
		t.Error(err)
	}
	for _, u := range []string{"https://127.0.0.1/", "https://169.254.169.254/latest", "https://[::1]/", "https://localhost/", "https://10.0.0.1/"} {
		var ce *CallbackError
		if err := d.Verify(context.Background(), "sub", u, "whsec_MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE="); !errors.As(err, &ce) || ce.Reason != "connection_refused" {
			t.Errorf("%s: %v", u, err)
		}
	}
	for range checksPerMin {
		_ = d.allowCheck("busy.example")
	}
	if d.allowCheck("busy.example") || !d.allowCheck("other.example") {
		t.Error("the limit of checks is per host")
	}
}

func TestCursorAndTTL(t *testing.T) {
	for _, n := range []int64{0, 35, 1 << 40} {
		if got, err := ParseCursor(Cursor(n)); err != nil || *got != n {
			t.Errorf("cursor %d: %v %v", n, got, err)
		}
	}
	for _, s := range []string{"1", "1.", "1.-1", "2.a", "x"} {
		if _, err := ParseCursor(s); err == nil {
			t.Errorf("accepted cursor %q", s)
		}
	}
	for in, want := range map[time.Duration]time.Duration{0: DefaultTTL, time.Second: MinTTL, 2 * time.Hour: 2 * time.Hour, 1000 * time.Hour: MaxTTL} {
		if got := GrantTTL(in); got != want {
			t.Errorf("GrantTTL(%s) = %s", in, got)
		}
	}
}
