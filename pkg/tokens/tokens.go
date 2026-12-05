// Package tokens creates and parses Prova bearer tokens.
//
// Format: prova_<kind>_<public_id>_<secret>
//   - kind:      agt (MCP client / agent), tok (API token), upl (one upload);
//   - public_id: 16 chars lowercase base32 (10 random bytes), looked up in the database;
//   - secret:    52 chars lowercase base32 (32 random bytes); only sha256(secret) is stored.
//
// The fixed "prova_" prefix lets secret scanners detect leaked tokens.
package tokens

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"strings"
)

// Kinds of token.
const (
	Agent  = "agt"
	API    = "tok"
	Upload = "upl"
)

var enc = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrMalformed is returned for strings that are not Prova tokens of the expected kind.
var ErrMalformed = errors.New("malformed prova token")

// Token is a freshly minted token.
type Token struct {
	Kind       string
	PublicID   string
	Secret     string
	SecretHash []byte
}

// String returns the full token value given to the user.
func (t Token) String() string { return "prova_" + t.Kind + "_" + t.PublicID + "_" + t.Secret }

// DisplayPrefix is the non-secret part shown in UIs.
func DisplayPrefix(kind, publicID string) string { return "prova_" + kind + "_" + publicID }

// New mints a random token of kind.
func New(kind string) (Token, error) {
	pub := make([]byte, 10)
	sec := make([]byte, 32)
	if _, err := rand.Read(pub); err != nil {
		return Token{}, err
	}
	if _, err := rand.Read(sec); err != nil {
		return Token{}, err
	}
	t := Token{Kind: kind, PublicID: strings.ToLower(enc.EncodeToString(pub)), Secret: strings.ToLower(enc.EncodeToString(sec))}
	t.SecretHash = Hash(t.Secret)
	return t, nil
}

// KindOf returns the kind of a Prova token, or "" for other strings.
func KindOf(s string) string {
	for _, k := range []string{Agent, API, Upload} {
		if strings.HasPrefix(s, "prova_"+k+"_") {
			return k
		}
	}
	return ""
}

// Parse splits a token of kind into its public id and secret.
func Parse(kind, s string) (publicID, secret string, err error) {
	s = strings.TrimSpace(s)
	p := "prova_" + kind + "_"
	if !strings.HasPrefix(s, p) {
		return "", "", ErrMalformed
	}
	pub, sec, ok := strings.Cut(strings.TrimPrefix(s, p), "_")
	if !ok || len(pub) != 16 || len(sec) != 52 {
		return "", "", ErrMalformed
	}
	return pub, sec, nil
}

// Hash returns sha256(s). Secrets are 256-bit random, so a fast hash is sufficient.
func Hash(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// Equal compares a secret with a stored hash in constant time.
func Equal(secret string, hash []byte) bool {
	return subtle.ConstantTimeCompare(Hash(secret), hash) == 1
}

// FromAuthorization extracts the token from an "Authorization: Bearer ..." header value.
func FromAuthorization(h string) string {
	const p = "Bearer "
	if len(h) > len(p) && strings.EqualFold(h[:len(p)], p) {
		return strings.TrimSpace(h[len(p):])
	}
	return ""
}
