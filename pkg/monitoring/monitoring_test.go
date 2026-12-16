package monitoring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const validToken = "sancho_abcdefghijklmnop_abcdefghijklmnopqrstuvwxyz234567abcdefghijklmnopqrst"

func TestParseToken(t *testing.T) {
	hint, err := ParseToken(" " + validToken + "\n")
	if err != nil || hint != "sancho_abcdefghijklmnop" {
		t.Fatalf("ParseToken = %q, %v", hint, err)
	}
	for _, bad := range []string{"", "sancho_", "prova_abcdefghijklmnop_x", "sancho_abc_def", strings.ToUpper(validToken)} {
		if _, err := ParseToken(bad); err == nil {
			t.Errorf("ParseToken(%q) accepted", bad)
		}
	}
}

func TestNormalizeEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"":                             DefaultEndpoint,
		"https://App.Sancho.Observer/": "https://app.sancho.observer",
		"https://sancho.acme.com:8443": "https://sancho.acme.com:8443",
	} {
		if got, err := NormalizeEndpoint(in, false); err != nil || got != want {
			t.Errorf("NormalizeEndpoint(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"http://sancho.acme.com", "https://sancho.acme.com/x", "https://u:p@sancho.acme.com", "ftp://x", "sancho.acme.com"} {
		if _, err := NormalizeEndpoint(bad, false); err == nil {
			t.Errorf("NormalizeEndpoint(%q) accepted", bad)
		}
	}
	if got, err := NormalizeEndpoint("http://localhost:8081", true); err != nil || got != "http://localhost:8081" {
		t.Errorf("http in development = %q, %v", got, err)
	}
}

func TestSeal(t *testing.T) {
	s := NewSealer([]byte("0123456789abcdef0123456789abcdef"))
	sealed, err := s.Seal(validToken)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), "sancho_") {
		t.Fatal("token stored in the clear")
	}
	if got, err := s.Open(sealed); err != nil || got != validToken {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if _, err := NewSealer([]byte("another key, at least 32 bytes long")).Open(sealed); !errors.Is(err, ErrSealed) {
		t.Fatalf("Open with another key: %v, want ErrSealed", err)
	}
}

func TestCheck(t *testing.T) {
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ExportPath {
			w.WriteHeader(404)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+validToken {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"invalid token"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer collector.Close()
	ctx := context.Background()
	hc := collector.Client()
	if err := Check(ctx, hc, collector.URL, validToken); err != nil {
		t.Fatalf("valid token: %v", err)
	}
	if err := Check(ctx, hc, collector.URL, "sancho_wrong"); !errors.Is(err, ErrRejected) {
		t.Fatalf("wrong token: %v, want ErrRejected", err)
	}
	if err := Check(ctx, hc, collector.URL+"/nope", validToken); err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("not a collector: %v", err)
	}
	// The public-only client refuses loopback addresses.
	if err := Check(ctx, PublicOnlyClient(2*time.Second), collector.URL, validToken); err == nil {
		t.Fatal("public-only client reached a loopback collector")
	}
}
