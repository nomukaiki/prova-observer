package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxRedirectURIs   = 10
	maxURILength      = 2000
	cimdDefaultTTL    = time.Hour      // when the document sends no Cache-Control max-age
	cimdMaxTTL        = 24 * time.Hour // upper bound on max-age
	cimdStaleTTL      = 24 * time.Hour // a copy this old still serves while the client's host is down
	cimdMaxBytes      = 64 << 10
	registerMaxBytes  = 16 << 10
	maxClientNameRune = 200
)

// forbiddenSchemes may never be redirect targets.
var forbiddenSchemes = map[string]bool{
	"javascript": true, "data": true, "file": true, "vbscript": true, "about": true,
	"blob": true, "ftp": true, "ws": true, "wss": true,
}

// validRedirectURI accepts https URLs, http loopback URLs (native apps, RFC 8252) and
// private-use URI schemes (e.g. cursor://…). Fragments are never allowed.
func validRedirectURI(raw string) error {
	if raw == "" || len(raw) > maxURILength {
		return errors.New("redirect URI is empty or too long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("redirect URI %q is not an absolute URI", raw)
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return fmt.Errorf("redirect URI %q must not contain a fragment", raw)
	}
	switch scheme := strings.ToLower(u.Scheme); {
	case scheme == "https":
		if u.Host == "" {
			return fmt.Errorf("redirect URI %q has no host", raw)
		}
	case scheme == "http":
		if !isLoopbackHost(u.Hostname()) {
			return fmt.Errorf("redirect URI %q: http is allowed only for loopback hosts", raw)
		}
	case forbiddenSchemes[scheme]:
		return fmt.Errorf("redirect URI scheme %q is not allowed", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("redirect URI %q must not contain credentials", raw)
	}
	return nil
}

// redirectMatches compares a requested redirect URI with a registered one: exact match,
// except that the port of http loopback URIs may vary (RFC 8252 §7.3).
func redirectMatches(registered, requested string) bool {
	if registered == requested {
		return true
	}
	a, err1 := url.Parse(registered)
	b, err2 := url.Parse(requested)
	if err1 != nil || err2 != nil || a.Scheme != "http" || b.Scheme != "http" {
		return false
	}
	return isLoopbackHost(a.Hostname()) && a.Hostname() == b.Hostname() &&
		a.Path == b.Path && a.RawQuery == b.RawQuery && b.User == nil && b.Fragment == ""
}

func (c *Client) allowsRedirect(uri string) bool {
	for _, r := range c.RedirectURIs {
		if redirectMatches(r, uri) {
			return true
		}
	}
	return false
}

// DisplayName is the client name to show people.
func (c *Client) DisplayName() string {
	name := c.Name
	if name == "" {
		name = "An application"
	}
	return name
}

// isMetadataDocumentID reports whether id is a Client ID Metadata Document URL.
func isMetadataDocumentID(id string) bool { return strings.HasPrefix(id, "https://") }

// errUnreachable marks a metadata document fetch that failed on the network or with a 5xx,
// as opposed to a document that was fetched and refused.
var errUnreachable = errors.New("unreachable")

// resolveClient returns the client for client_id, or nil and a reason to show the person
// for unknown or refused clients. An https client_id is a Client ID Metadata Document: it
// is fetched, validated and cached for as long as its Cache-Control allows (an hour by
// default, at most a day). While the client's host is unreachable, a copy fetched in the
// last day is still used; a document that is gone or invalid is not.
func (s *Server) resolveClient(ctx context.Context, id string) (*Client, string, error) {
	const unknown = "Unknown application (client_id). Ask the application to register again."
	if id == "" || len(id) > maxURILength {
		return nil, unknown, nil
	}
	c, err := s.o.Store.getClient(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if !isMetadataDocumentID(id) {
		if c == nil || c.Kind != "dcr" {
			return nil, unknown, nil
		}
		return c, "", nil
	}
	if c != nil && c.Kind != "cimd" {
		c = nil
	}
	now := time.Now()
	if c != nil && c.fresh(now) {
		return c, "", nil
	}
	fetched, err := s.fetchMetadataDocument(ctx, id, now)
	if err != nil {
		if c != nil && errors.Is(err, errUnreachable) && now.Sub(c.FetchedAt) < cimdStaleTTL {
			s.log.Warn("oauth: client metadata document unreachable, using cached copy", "client_id", id, "err", err)
			return c, "", nil
		}
		s.log.Info("oauth: client metadata document rejected", "client_id", id, "err", err)
		return nil, fmt.Sprintf("Prova could not use the client metadata document of this application (%s): %v.", hostOf(id), err), nil
	}
	if err := s.o.Store.saveClient(ctx, fetched); err != nil {
		return nil, "", err
	}
	return fetched, "", nil
}

// fresh reports whether a cached metadata document may be used without fetching it again.
// Rows from before expires_at existed fall back to the default lifetime.
func (c *Client) fresh(now time.Time) bool {
	if !c.ExpiresAt.IsZero() {
		return now.Before(c.ExpiresAt)
	}
	return !c.FetchedAt.IsZero() && now.Sub(c.FetchedAt) < cimdDefaultTTL
}

// cacheLifetime returns how long a metadata document may be reused, from its
// Cache-Control header: no-store and no-cache mean every authorization fetches it again,
// max-age is honoured up to a day, and anything else gets an hour.
func cacheLifetime(h http.Header) time.Duration {
	ttl := cimdDefaultTTL
	for _, part := range strings.Split(strings.Join(h.Values("Cache-Control"), ","), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(strings.ToLower(part)), "=")
		switch k {
		case "no-store", "no-cache":
			return 0
		case "max-age", "s-maxage":
			if n, err := strconv.Atoi(strings.Trim(v, `"`)); err == nil && n >= 0 {
				ttl = time.Duration(n) * time.Second
			}
		}
	}
	return min(ttl, cimdMaxTTL)
}

type clientMetadata struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri"`
	LogoURI                 string   `json:"logo_uri"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	ApplicationType         string   `json:"application_type"`
	Scope                   string   `json:"scope"`
}

func (m *clientMetadata) validate() error {
	if len(m.RedirectURIs) == 0 || len(m.RedirectURIs) > maxRedirectURIs {
		return fmt.Errorf("redirect_uris must list 1 to %d URIs", maxRedirectURIs)
	}
	for _, r := range m.RedirectURIs {
		if err := validRedirectURI(r); err != nil {
			return err
		}
	}
	if m.TokenEndpointAuthMethod != "" && m.TokenEndpointAuthMethod != "none" {
		return errors.New("only public clients (token_endpoint_auth_method \"none\") are supported")
	}
	// Grant types this server never issues (e.g. jwt-bearer, listed by Claude) are ignored:
	// the client can still use the code flow. Only a client that cannot use it is refused.
	if len(m.GrantTypes) > 0 && !slices.Contains(m.GrantTypes, "authorization_code") {
		return errors.New("grant_types must include authorization_code")
	}
	for _, rt := range m.ResponseTypes {
		if rt != "code" {
			return fmt.Errorf("response type %q is not supported", rt)
		}
	}
	m.ClientName = strings.TrimSpace(m.ClientName)
	if len([]rune(m.ClientName)) > maxClientNameRune {
		return errors.New("client_name is too long")
	}
	// client_uri and logo_uri are informational: anything but a plain https URL is dropped.
	m.ClientURI = httpsURLOrEmpty(m.ClientURI)
	m.LogoURI = httpsURLOrEmpty(m.LogoURI)
	return nil
}

func httpsURLOrEmpty(raw string) string {
	if raw == "" || len(raw) > maxURILength {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func (s *Server) fetchMetadataDocument(ctx context.Context, id string, now time.Time) (*Client, error) {
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("client_id must be an https URL with a path")
	}
	// Dot segments would let one URL name another document (draft-ietf-oauth-client-id-metadata-document §3).
	for _, seg := range strings.Split(u.EscapedPath(), "/") {
		if seg == "." || seg == ".." {
			return nil, errors.New("client_id must not contain dot path segments")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.o.MetadataClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnreachable, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: HTTP %d", errUnreachable, res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, cimdMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnreachable, err)
	}
	if len(body) > cimdMaxBytes {
		return nil, errors.New("the document is too large")
	}
	var m clientMetadata
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, errors.New("the document is not a JSON object")
	}
	if m.ClientID != id {
		return nil, errors.New("its client_id does not match its URL")
	}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return &Client{ID: id, Kind: "cimd", Name: m.ClientName, ClientURI: m.ClientURI, LogoURI: m.LogoURI,
		RedirectURIs: m.RedirectURIs, FetchedAt: now, ExpiresAt: now.Add(cacheLifetime(res.Header))}, nil
}

// register implements RFC 7591 dynamic client registration for public clients.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var m clientMetadata
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, registerMaxBytes))
	if err := dec.Decode(&m); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "body must be a JSON client metadata document")
		return
	}
	if err := m.validate(); err != nil {
		code := "invalid_client_metadata"
		if strings.Contains(err.Error(), "redirect") {
			code = "invalid_redirect_uri"
		}
		writeOAuthError(w, http.StatusBadRequest, code, err.Error())
		return
	}
	c := &Client{ID: "sdc_" + strings.ToLower(newToken("")[:26]), Kind: "dcr", Name: m.ClientName, ClientURI: m.ClientURI, RedirectURIs: m.RedirectURIs}
	if err := s.o.Store.saveClient(r.Context(), c); err != nil {
		s.log.Error("oauth: register client", "err", err)
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again later")
		return
	}
	resp := map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        time.Now().Unix(),
		"redirect_uris":              c.RedirectURIs,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	}
	if c.Name != "" {
		resp["client_name"] = c.Name
	}
	if c.ClientURI != "" {
		resp["client_uri"] = c.ClientURI
	}
	writeJSON(w, http.StatusCreated, resp)
}

// publicOnlyClient fetches client metadata documents without reaching private networks:
// every connection's address is checked after DNS resolution (so rebinding does not help),
// redirects are not followed and proxies are not used.
func publicOnlyClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if !isPublicAddr(ap.Addr()) {
				return fmt.Errorf("address %s is not public", ap.Addr())
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            dialer.DialContext,
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  5 * time.Second,
			MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func isPublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() &&
		!a.IsMulticast() && !a.IsUnspecified() && !cgnat.Contains(a)
}
