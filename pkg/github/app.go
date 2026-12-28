// Package github is Prova's GitHub App: it reads pull request metadata and keeps one
// comment per pull request with a summary of its proofs. It talks to the REST API with
// net/http and signs App JWTs itself (RS256), so it needs no SDK.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App is a GitHub App's credentials.
type App struct {
	ID            int64
	Key           *rsa.PrivateKey
	WebhookSecret string
	// APIURL defaults to https://api.github.com (GitHub Enterprise: https://HOST/api/v3).
	APIURL string
	// ClientID and ClientSecret are the App's OAuth credentials. With them, the install
	// button returns people to Prova, which checks on GitHub that the person who installed
	// the App can see the installation before linking it to their team (ADR 0021).
	ClientID     string
	ClientSecret string
	// WebURL defaults to https://github.com (GitHub Enterprise: https://HOST).
	WebURL string
	HTTP   *http.Client

	mu         sync.Mutex
	tokens     map[int64]cachedToken
	installURL string
}

type cachedToken struct {
	value   string
	expires time.Time
}

// NewApp parses a PEM private key (PKCS#1 or PKCS#8). Literal "\n" sequences are accepted
// so the key can come from a single-line environment variable.
func NewApp(id int64, privateKeyPEM, webhookSecret string) (*App, error) {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(privateKeyPEM, `\n`, "\n")))
	if block == nil {
		return nil, errors.New("github: PROVA_GITHUB_PRIVATE_KEY is not a PEM key")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else if k8, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rk, ok := k8.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("github: private key is not RSA")
		}
		key = rk
	} else {
		return nil, fmt.Errorf("github: parse private key: %w", err)
	}
	return &App{ID: id, Key: key, WebhookSecret: webhookSecret, APIURL: "https://api.github.com", HTTP: &http.Client{Timeout: 20 * time.Second}, tokens: map[int64]cachedToken{}}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwt returns an App JWT valid for 9 minutes.
func (a *App) jwt() (string, error) {
	now := time.Now()
	header := b64([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": strconv.FormatInt(a.ID, 10)})
	signing := header + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(nil, a.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64(sig), nil
}

func (a *App) do(ctx context.Context, method, path, token string, body, out any) error {
	_, err := a.send(ctx, method, path, token, body, out)
	return err
}

// send is do that also returns the response's headers, for endpoints paged by cursor.
func (a *App) send(ctx context.Context, method, path, token string, body, out any) (http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(a.APIURL, "/")+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, &APIError{Status: resp.StatusCode, Body: string(b)}
	}
	if out == nil {
		return resp.Header, nil
	}
	return resp.Header, json.NewDecoder(resp.Body).Decode(out)
}

// APIError is a non-2xx GitHub response.
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string { return fmt.Sprintf("github: HTTP %d: %s", e.Status, e.Body) }

// InstallationToken returns a cached installation access token.
func (a *App) InstallationToken(ctx context.Context, installationID int64) (string, error) {
	a.mu.Lock()
	if t, ok := a.tokens[installationID]; ok && time.Until(t.expires) > 5*time.Minute {
		a.mu.Unlock()
		return t.value, nil
	}
	a.mu.Unlock()
	j, err := a.jwt()
	if err != nil {
		return "", err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := a.do(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installationID), j, nil, &out); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.tokens[installationID] = cachedToken{value: out.Token, expires: out.ExpiresAt}
	a.mu.Unlock()
	return out.Token, nil
}

// InstallURL returns the page where people install the App on their repositories,
// https://github.com/apps/<slug>/installations/new, looked up once from GitHub.
func (a *App) InstallURL(ctx context.Context) (string, error) {
	a.mu.Lock()
	u := a.installURL
	a.mu.Unlock()
	if u != "" {
		return u, nil
	}
	j, err := a.jwt()
	if err != nil {
		return "", err
	}
	var out struct {
		HTMLURL string `json:"html_url"`
	}
	if err := a.do(ctx, http.MethodGet, "/app", j, nil, &out); err != nil {
		return "", err
	}
	if out.HTMLURL == "" {
		return "", errors.New("github: the App has no html_url")
	}
	u = strings.TrimSuffix(out.HTMLURL, "/") + "/installations/new"
	a.mu.Lock()
	a.installURL = u
	a.mu.Unlock()
	return u, nil
}

// PullRequest is the subset of GitHub's pull request object Prova stores.
type PullRequest struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	State   string `json:"state"`
	HTMLURL string `json:"html_url"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	MergedAt *time.Time `json:"merged_at"`
	Draft    bool       `json:"draft"`
}

// PullRequestState is the state Prova stores for a pull request: "merged" once merged,
// "draft" for an open draft, otherwise GitHub's "open" or "closed".
func PullRequestState(state string, draft bool, mergedAt *time.Time) string {
	switch {
	case mergedAt != nil:
		return "merged"
	case state == "open" && draft:
		return "draft"
	}
	return state
}

// GetPublicPullRequest fetches a pull request of a public repository without credentials,
// for repositories the App does not cover. GitHub allows 60 such requests an hour per IP
// address. apiURL defaults to https://api.github.com.
func GetPublicPullRequest(ctx context.Context, hc *http.Client, apiURL, repo string, number int) (*PullRequest, error) {
	if apiURL == "" {
		apiURL = "https://api.github.com"
	}
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}
	a := &App{APIURL: apiURL, HTTP: hc}
	var pr PullRequest
	return &pr, a.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", repo, number), "", nil, &pr)
}

// GetPullRequest fetches a pull request.
func (a *App) GetPullRequest(ctx context.Context, installationID int64, repo string, number int) (*PullRequest, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	var pr PullRequest
	return &pr, a.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", repo, number), tok, nil, &pr)
}

// UpsertComment edits commentID when it still exists, otherwise creates a comment. With
// commentID 0 it first looks for an earlier Prova comment (one starting with Marker), so a
// pull request keeps one Prova comment whichever job wrote it first. It returns the
// comment's id.
func (a *App) UpsertComment(ctx context.Context, installationID int64, repo string, number int, commentID int64, body string) (int64, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return 0, err
	}
	if commentID == 0 {
		if commentID, err = a.findComment(ctx, tok, repo, number); err != nil {
			return 0, err
		}
	}
	var out struct {
		ID int64 `json:"id"`
	}
	if commentID != 0 {
		err := a.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/issues/comments/%d", repo, commentID), tok, map[string]string{"body": body}, &out)
		var ae *APIError
		if err == nil {
			return out.ID, nil
		}
		if !errors.As(err, &ae) || ae.Status != http.StatusNotFound {
			return 0, err
		}
	}
	err = a.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number), tok, map[string]string{"body": body}, &out)
	return out.ID, err
}

// CreateComment posts a new comment on a pull request and returns its id and web link.
func (a *App) CreateComment(ctx context.Context, installationID int64, repo string, number int, body string) (int64, string, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return 0, "", err
	}
	var out struct {
		ID      int64  `json:"id"`
		HTMLURL string `json:"html_url"`
	}
	err = a.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number), tok, map[string]string{"body": body}, &out)
	return out.ID, out.HTMLURL, err
}

// VerifySignature checks X-Hub-Signature-256 against the webhook secret.
func (a *App) VerifySignature(body []byte, header string) bool {
	if a.WebhookSecret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	want, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(a.WebhookSecret))
	m.Write(body)
	return hmac.Equal(m.Sum(nil), want)
}
