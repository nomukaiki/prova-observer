// Package slack is Prova's Slack app: Add to Slack (OAuth v2), the few Web API methods
// Prova calls, and sealing the workspace's bot token for storage (ADR 0026).
package slack

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Scopes are the bot scopes Prova asks for: post in channels (public ones without joining),
// list channels, find people by e-mail address and write to them directly.
var Scopes = []string{"chat:write", "chat:write.public", "channels:read", "groups:read", "im:write", "users:read", "users:read.email"}

// App is a Slack app's OAuth client.
type App struct {
	ClientID, ClientSecret string
	// RedirectURL is the app's one OAuth redirect URL. Empty means <public URL>/slack/oauth
	// of the team the person connects from (one team per deployment). A distribution hosting
	// many teams on one host for the callback sets it.
	RedirectURL string
	// WebURL and APIURL default to https://slack.com and https://slack.com/api (tests).
	WebURL, APIURL string
	HTTP           *http.Client
}

// New returns the app, or nil when clientID or clientSecret is empty (Slack is off).
func New(clientID, clientSecret, redirectURL string) *App {
	if clientID == "" || clientSecret == "" {
		return nil
	}
	return &App{ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL}
}

// WithBaseURL points the app at another Slack, e.g. https://slack-gov.com for GovSlack:
// pages under base, the Web API under base/api. Empty keeps slack.com.
func (a *App) WithBaseURL(base string) *App {
	if a != nil && base != "" {
		a.WebURL, a.APIURL = strings.TrimSuffix(base, "/"), strings.TrimSuffix(base, "/")+"/api"
	}
	return a
}

func (a *App) web() string {
	if a.WebURL != "" {
		return strings.TrimSuffix(a.WebURL, "/")
	}
	return "https://slack.com"
}

func (a *App) api() string {
	if a.APIURL != "" {
		return strings.TrimSuffix(a.APIURL, "/")
	}
	return "https://slack.com/api"
}

func (a *App) client() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// AuthorizeURL is Slack's install page; Slack returns to redirectURL with code and state.
func (a *App) AuthorizeURL(state, redirectURL string) string {
	return a.web() + "/oauth/v2/authorize?" + url.Values{
		"client_id": {a.ClientID}, "scope": {strings.Join(Scopes, ",")}, "redirect_uri": {redirectURL}, "state": {state},
	}.Encode()
}

// Error is an error answer of the Web API ({"ok": false, "error": "..."}).
type Error struct {
	Method, Code string
}

func (e *Error) Error() string { return "slack: " + e.Method + ": " + e.Code }

// Code returns the Web API error code of err, or "".
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Revoked reports whether err means the workspace's token no longer works: the app was
// uninstalled or the token revoked.
func Revoked(err error) bool {
	switch Code(err) {
	case "invalid_auth", "account_inactive", "token_revoked", "token_expired", "not_authed", "team_access_not_granted":
		return true
	}
	return false
}

// RateLimited is returned on HTTP 429; RetryAfter is Slack's Retry-After.
type RateLimited struct{ RetryAfter time.Duration }

func (e *RateLimited) Error() string {
	return fmt.Sprintf("slack: rate limited, retry after %s", e.RetryAfter)
}

// call posts form (or a JSON body when body is not url.Values) to method and decodes the
// answer into out, which must embed ok/error handling through the envelope.
func (a *App) call(ctx context.Context, method, token string, body any, out any) error {
	var req *http.Request
	var err error
	switch b := body.(type) {
	case url.Values:
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, a.api()+"/"+method, strings.NewReader(b.Encode()))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	default:
		var raw []byte
		if raw, err = json.Marshal(b); err == nil {
			req, err = http.NewRequestWithContext(ctx, http.MethodPost, a.api()+"/"+method, strings.NewReader(string(raw)))
			if err == nil {
				req.Header.Set("Content-Type", "application/json; charset=utf-8")
			}
		}
	}
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		d, _ := time.ParseDuration(resp.Header.Get("Retry-After") + "s")
		return &RateLimited{RetryAfter: d}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("slack: %s: HTTP %d", method, resp.StatusCode)
	}
	var env struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("slack: %s: %w", method, err)
	}
	if !env.OK {
		return &Error{Method: method, Code: env.Error}
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Install is what Slack returns for an installation.
type Install struct {
	BotToken  string
	BotUserID string
	TeamID    string
	TeamName  string
	// Installer is the Slack user who installed the app.
	Installer string
}

// Exchange turns the code from the redirect into the workspace's bot token.
func (a *App) Exchange(ctx context.Context, code, redirectURL string) (Install, error) {
	var out struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		BotUserID   string `json:"bot_user_id"`
		Team        struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"team"`
		AuthedUser struct {
			ID string `json:"id"`
		} `json:"authed_user"`
	}
	err := a.call(ctx, "oauth.v2.access", "", url.Values{
		"client_id": {a.ClientID}, "client_secret": {a.ClientSecret}, "code": {code}, "redirect_uri": {redirectURL},
	}, &out)
	if err != nil {
		return Install{}, err
	}
	if out.AccessToken == "" || out.Team.ID == "" {
		return Install{}, errors.New("slack: oauth.v2.access returned no bot token")
	}
	return Install{BotToken: out.AccessToken, BotUserID: out.BotUserID, TeamID: out.Team.ID, TeamName: out.Team.Name, Installer: out.AuthedUser.ID}, nil
}

// WorkspaceURL returns the workspace's address (auth.test), e.g. https://acme.slack.com/.
func (a *App) WorkspaceURL(ctx context.Context, token string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	err := a.call(ctx, "auth.test", token, url.Values{}, &out)
	return out.URL, err
}

// Revoke revokes the bot token (auth.revoke), uninstalling nothing else.
func (a *App) Revoke(ctx context.Context, token string) error {
	return a.call(ctx, "auth.revoke", token, url.Values{}, nil)
}

// Channel is a conversation the bot may post in.
type Channel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsPrivate bool   `json:"is_private"`
	IsMember  bool   `json:"is_member"`
}

// Channels lists public channels and the private channels the bot was invited to, without
// archived ones, at most max.
func (a *App) Channels(ctx context.Context, token string, max int) ([]Channel, error) {
	var all []Channel
	cursor := ""
	for len(all) < max {
		var out struct {
			Channels []Channel `json:"channels"`
			Meta     struct {
				NextCursor string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		q := url.Values{"types": {"public_channel,private_channel"}, "exclude_archived": {"true"}, "limit": {"200"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		if err := a.call(ctx, "conversations.list", token, q, &out); err != nil {
			return nil, err
		}
		for _, c := range out.Channels {
			if c.IsPrivate && !c.IsMember {
				continue
			}
			all = append(all, c)
		}
		if cursor = out.Meta.NextCursor; cursor == "" {
			break
		}
	}
	if len(all) > max {
		all = all[:max]
	}
	return all, nil
}

// Channel returns one conversation (conversations.info).
func (a *App) Channel(ctx context.Context, token, id string) (Channel, error) {
	var out struct {
		Channel Channel `json:"channel"`
	}
	err := a.call(ctx, "conversations.info", token, url.Values{"channel": {id}}, &out)
	return out.Channel, err
}

// ErrNoUser means nobody in the workspace has the e-mail address.
var ErrNoUser = errors.New("slack: no user with that e-mail address")

// UserByEmail returns the Slack user id of the workspace member with email.
func (a *App) UserByEmail(ctx context.Context, token, email string) (string, error) {
	var out struct {
		User struct {
			ID      string `json:"id"`
			Deleted bool   `json:"deleted"`
		} `json:"user"`
	}
	err := a.call(ctx, "users.lookupByEmail", token, url.Values{"email": {email}}, &out)
	if Code(err) == "users_not_found" || (err == nil && out.User.Deleted) {
		return "", ErrNoUser
	}
	return out.User.ID, err
}

// Message is a chat.postMessage body: text is the notification and fallback, blocks the
// formatted message.
type Message struct {
	Channel     string          `json:"channel"`
	Text        string          `json:"text"`
	Blocks      json.RawMessage `json:"blocks,omitempty"`
	UnfurlLinks bool            `json:"unfurl_links"`
	UnfurlMedia bool            `json:"unfurl_media"`
}

// Post sends m. A channel of a user (U…) is a direct message: Prova opens the conversation
// with conversations.open first.
func (a *App) Post(ctx context.Context, token string, m Message) error {
	if strings.HasPrefix(m.Channel, "U") || strings.HasPrefix(m.Channel, "W") {
		var out struct {
			Channel struct {
				ID string `json:"id"`
			} `json:"channel"`
		}
		if err := a.call(ctx, "conversations.open", token, url.Values{"users": {m.Channel}}, &out); err != nil {
			return err
		}
		m.Channel = out.Channel.ID
	}
	return a.call(ctx, "chat.postMessage", token, m, nil)
}

// Sealing: the bot token is stored encrypted with AES-256-GCM under a key derived from the
// app's client secret, so a copy of the database alone does not post to anyone's Slack.
// Rotating the client secret means reconnecting the workspace.

func (a *App) key() []byte {
	m := hmac.New(sha256.New, []byte(a.ClientSecret))
	m.Write([]byte("prova slack token key\x00" + a.ClientID))
	return m.Sum(nil)
}

// Seal encrypts a bot token for storage.
func (a *App) Seal(token string) ([]byte, error) {
	block, err := aes.NewCipher(a.key())
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(token), nil), nil
}

// ErrSealed means a stored token cannot be opened: the client secret changed.
var ErrSealed = errors.New("slack: stored token was sealed with another client secret; connect Slack again")

// Open decrypts a token sealed by Seal.
func (a *App) Open(sealed []byte) (string, error) {
	block, err := aes.NewCipher(a.key())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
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

// Escape makes s safe inside Slack's mrkdwn text and link labels.
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
