// Package monitoring holds what the API and the MCP server share about Sancho monitoring
// per team (ADR 0042): ingest token checks, sealing the token for storage, the HTTP
// client that only reaches public addresses, and the collector check.
//
// Every team can send the usage of Prova's MCP server to its own Sancho server: Settings
// > Sancho takes the collector endpoint and an ingest token. Tool arguments and results are
// never sent; agent and team ids are hashed with a salt of the team's own.
package monitoring

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
)

// DefaultEndpoint is the hosted Sancho collector.
const DefaultEndpoint = "https://app.sancho.observer"

// ExportPath is the collector RPC the Sancho SDK posts events to.
const ExportPath = "/sancho.collector.v1.CollectorService/Export"

// ParseToken checks the shape of a Sancho ingest token (sancho_<16 chars>_<52 chars>) and
// returns its non-secret display prefix (sancho_<16 chars>).
func ParseToken(s string) (hint string, err error) {
	s = strings.TrimSpace(s)
	pub, sec, ok := strings.Cut(strings.TrimPrefix(s, "sancho_"), "_")
	if !strings.HasPrefix(s, "sancho_") || !ok || len(pub) != 16 || len(sec) != 52 || !base32ish(pub) || !base32ish(sec) {
		return "", errors.New("that is not a Sancho ingest token: it starts with sancho_ and Sancho shows it once, when you create it in the server's Setup & tokens tab")
	}
	return "sancho_" + pub, nil
}

func base32ish(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

// NormalizeEndpoint returns the collector origin, e.g. https://app.sancho.observer. Only
// https is accepted unless allowHTTP (local development).
func NormalizeEndpoint(s string, allowHTTP bool) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return DefaultEndpoint, nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("the Sancho address is an origin such as https://app.sancho.observer")
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return "", errors.New("the Sancho address must start with https://")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// NewSalt returns a random identity salt for a team.
func NewSalt() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Sealer encrypts ingest tokens for storage with AES-256-GCM under a key derived from the
// deployment's signing key.
type Sealer struct{ key [32]byte }

// NewSealer derives the sealing key from secret (PROVA_SIGNING_KEY).
func NewSealer(secret []byte) *Sealer {
	return &Sealer{key: sha256.Sum256(append([]byte("prova sancho token v1\x00"), secret...))}
}

// Seal encrypts token.
func (s *Sealer) Seal(token string) ([]byte, error) {
	gcm, err := s.gcm()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(token), nil), nil
}

// ErrSealed means a stored token cannot be opened: the signing key changed.
var ErrSealed = errors.New("monitoring: the stored Sancho token was sealed with another signing key; paste the token again")

// Open decrypts a sealed token.
func (s *Sealer) Open(sealed []byte) (string, error) {
	gcm, err := s.gcm()
	if err != nil {
		return "", err
	}
	if len(sealed) < gcm.NonceSize() {
		return "", ErrSealed
	}
	out, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
	if err != nil {
		return "", ErrSealed
	}
	return string(out), nil
}

func (s *Sealer) gcm() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// PublicOnlyClient is the HTTP client for addresses that teams and their agents choose (Sancho
// endpoints, event callbacks): every connection's
// address is checked after DNS resolution (so rebinding does not help), redirects are not
// followed and proxies are not used, so a team cannot point Prova at private networks.
func PublicOnlyClient(timeout time.Duration) *http.Client {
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
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            dialer.DialContext,
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  10 * time.Second,
			MaxResponseHeaderBytes: 16 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// notPublic are special-purpose ranges (IANA registries) that netip has no predicate for:
// "this network", carrier NAT, protocol assignments, documentation, benchmarking, reserved,
// and the IPv6 ranges that embed an IPv4 address and so could reach a private one.
var notPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, p := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16", "fec0::/10",
	} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

func isPublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() &&
		!a.IsMulticast() && !a.IsUnspecified() &&
		!slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
}

// ErrRejected means the collector answered but refused the token.
var ErrRejected = errors.New("Sancho did not accept this token: create a new one for the server in Sancho and paste it here")

// Check sends an empty batch to the collector, which authenticates the token and stores
// nothing. It returns ErrRejected for a refused token and a readable error when the
// collector cannot be reached.
func Check(ctx context.Context, hc *http.Client, endpoint, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+ExportPath, bytes.NewReader([]byte("{}")))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Sancho at %s", endpoint)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrRejected
	}
	var ce struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &ce) == nil && (ce.Code == "unauthenticated" || ce.Code == "permission_denied") {
		return ErrRejected
	}
	return fmt.Errorf("%s does not look like a Sancho collector (HTTP %d)", endpoint, resp.StatusCode)
}

// Config is what the MCP server needs to report a team's usage.
type Config struct {
	Endpoint     string `json:"endpoint"`
	Token        string `json:"token"`
	IdentitySalt string `json:"identity_salt"`
}

// ConfigPath is the API route where the MCP server, authenticated as the token exchange
// client, reads a team's Sancho connection: GET ConfigPath?team=<id>. 204 means off.
const ConfigPath = "/oauth/mcp/monitoring"
