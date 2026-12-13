package oauth

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// claudeDocument is Claude's published metadata document (claude.ai, 2026-12-13).
const claudeDocument = `{"client_id":"%s","client_name":"Claude","client_uri":"https://claude.ai",
"redirect_uris":["https://claude.ai/api/mcp/auth_callback"],
"grant_types":["authorization_code","refresh_token","urn:ietf:params:oauth:grant-type:jwt-bearer"],
"response_types":["code"],"token_endpoint_auth_method":"none"%s}`

func metadataServer(t *testing.T, h http.HandlerFunc) (*Server, string) {
	t.Helper()
	ts := httptest.NewTLSServer(h)
	t.Cleanup(ts.Close)
	return &Server{o: Options{MetadataClient: ts.Client()}, log: slog.Default()}, ts.URL
}

func TestFetchMetadataDocument(t *testing.T) {
	now := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)
	var id, base string
	s, url := metadataServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/claude":
			w.Header().Set("Cache-Control", "public, max-age=600")
			fmt.Fprintf(w, claudeDocument, id, `,"logo_uri":"https://claude.ai/logo.png"`)
		case "/js-logo":
			fmt.Fprintf(w, claudeDocument, base+"/js-logo", `,"logo_uri":"javascript:alert(1)"`)
		case "/other":
			fmt.Fprintf(w, claudeDocument, "https://claude.ai/oauth/mcp-oauth-client-metadata", "")
		case "/down":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	})
	base = url
	id = base + "/claude"

	c, err := s.fetchMetadataDocument(t.Context(), id, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.Kind != "cimd" || c.Name != "Claude" || c.LogoURI != "https://claude.ai/logo.png" || !c.allowsRedirect("https://claude.ai/api/mcp/auth_callback") {
		t.Fatalf("client = %+v", c)
	}
	if c.allowsRedirect("https://evil.example/api/mcp/auth_callback") {
		t.Fatal("redirect outside the document allowed")
	}
	if want := now.Add(10 * time.Minute); !c.ExpiresAt.Equal(want) || !c.fresh(now.Add(9*time.Minute)) || c.fresh(now.Add(11*time.Minute)) {
		t.Fatalf("expires %v, want %v", c.ExpiresAt, want)
	}

	if c, err := s.fetchMetadataDocument(t.Context(), base+"/js-logo", now); err != nil || c.LogoURI != "" {
		t.Fatalf("javascript: logo kept: %+v %v", c, err)
	}
	for path, want := range map[string]string{
		"/other":     "does not match",
		"/missing":   "HTTP 404",
		"/a/../down": "dot path segments",
		"/":          "with a path",
	} {
		_, err := s.fetchMetadataDocument(t.Context(), base+path, now)
		if err == nil || !strings.Contains(err.Error(), want) || errors.Is(err, errUnreachable) {
			t.Errorf("%s: err = %v, want %q and not unreachable", path, err, want)
		}
	}
	if _, err := s.fetchMetadataDocument(t.Context(), base+"/down", now); !errors.Is(err, errUnreachable) {
		t.Errorf("5xx: err = %v, want unreachable", err)
	}
	if _, err := s.fetchMetadataDocument(t.Context(), "http://claude.ai/oauth/x", now); err == nil {
		t.Error("http client_id accepted")
	}
}

func TestCacheLifetime(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"":                       time.Hour,
		"max-age=600":            10 * time.Minute,
		"public, max-age=0":      0,
		"no-store":               0,
		"max-age=600, no-cache":  0,
		"max-age=31536000":       24 * time.Hour,
		"max-age=nonsense":       time.Hour,
		`private, max-age="120"`: 2 * time.Minute,
	} {
		h := http.Header{}
		if in != "" {
			h.Set("Cache-Control", in)
		}
		if got := cacheLifetime(h); got != want {
			t.Errorf("Cache-Control %q: %v, want %v", in, got, want)
		}
	}
	// Rows cached before expires_at existed keep the old one-hour lifetime.
	now := time.Now()
	if !(&Client{FetchedAt: now.Add(-30 * time.Minute)}).fresh(now) || (&Client{FetchedAt: now.Add(-2 * time.Hour)}).fresh(now) {
		t.Error("legacy rows")
	}
}

func TestValidateClaudeCode(t *testing.T) {
	// Claude Code's document lists loopback callbacks without a port; any port matches.
	m := clientMetadata{ClientName: "Claude Code", RedirectURIs: []string{"http://localhost/callback", "http://127.0.0.1/callback"}, TokenEndpointAuthMethod: "none"}
	if err := m.validate(); err != nil {
		t.Fatal(err)
	}
	c := &Client{RedirectURIs: m.RedirectURIs}
	if !c.allowsRedirect("http://localhost:53123/callback") || c.allowsRedirect("http://localhost:53123/other") || c.allowsRedirect("http://evil.example:53123/callback") {
		t.Error("loopback redirect matching")
	}
	if !isLoopbackRedirect("http://localhost:53123/callback") || isLoopbackRedirect("https://claude.ai/api/mcp/auth_callback") {
		t.Error("isLoopbackRedirect")
	}
}

func TestIsPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"160.79.104.10": true, "2606:4700::1": true,
		"127.0.0.1": false, "10.0.0.1": false, "192.168.1.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "::1": false, "fd00::1": false, "::ffff:10.0.0.1": false, "0.0.0.0": false,
	} {
		if got := isPublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
}

func TestConsentPage(t *testing.T) {
	s := &Server{log: slog.Default()}
	render := func(d consentData) (string, http.Header) {
		w := httptest.NewRecorder()
		s.renderConsent(w, d)
		return w.Body.String(), w.Header()
	}

	body, h := render(consentData{Resource: "Prova", Client: "Claude", Initial: "C", Verified: true, ClientHost: "claude.ai",
		RedirectHost: "claude.ai", Logo: "https://cdn.claude.ai/logo.png"})
	if !strings.Contains(body, `src="https://cdn.claude.ai/logo.png"`) || !strings.Contains(body, "Published by claude.ai") {
		t.Errorf("verified client: %s", body)
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src https://cdn.claude.ai;") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	if strings.Contains(body, "a program on this computer") {
		t.Error("loopback note for an https redirect")
	}

	body, _ = render(consentData{Resource: "Prova", Client: "Claude Code", Initial: "C", Verified: true, ClientHost: "claude.ai",
		RedirectHost: "localhost:53123", Loopback: true})
	if !strings.Contains(body, "a program on this computer") || !strings.Contains(body, `class="mark"`) {
		t.Errorf("loopback client: %s", body)
	}

	body, h = render(consentData{Resource: "Prova", Client: "Claude", Initial: "C", ClientHost: "sdc_x", RedirectHost: "evil.example"})
	if !strings.Contains(body, "Name not verified") || strings.Contains(body, "Published by") || strings.Contains(h.Get("Content-Security-Policy"), "img-src") {
		t.Errorf("unverified client: %s", body)
	}
}
