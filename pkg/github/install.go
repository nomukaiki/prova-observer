package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// LinksInstalls reports whether the App has OAuth credentials, so an installation can be
// checked against the person who made it (ADR 0019).
func (a *App) LinksInstalls() bool { return a != nil && a.ClientID != "" && a.ClientSecret != "" }

func (a *App) webURL() string {
	if a.WebURL != "" {
		return strings.TrimSuffix(a.WebURL, "/")
	}
	return "https://github.com"
}

// AuthorizeURL is GitHub's OAuth page for the App's user authorization; GitHub sends the
// person back to the App's callback URL with code and state.
func (a *App) AuthorizeURL(state string) string {
	return a.webURL() + "/login/oauth/authorize?" + url.Values{"client_id": {a.ClientID}, "state": {state}}.Encode()
}

// ExchangeCode turns an OAuth code from the callback into a user access token.
func (a *App) ExchangeCode(ctx context.Context, code string) (string, error) {
	form := url.Values{"client_id": {a.ClientID}, "client_secret": {a.ClientSecret}, "code": {code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.webURL()+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", &APIError{Status: resp.StatusCode, Body: string(b)}
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("github: code exchange: %s", out.Error)
	}
	return out.AccessToken, nil
}

// Installation is the subset of GitHub's installation object Prova uses.
type Installation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
	} `json:"account"`
}

// ErrNoAccess means the person cannot see the installation on GitHub.
var ErrNoAccess = errors.New("github: the installation is not accessible to this user")

// UserInstallation returns installationID when the user behind userToken can access it on
// GitHub (GET /user/installations), and ErrNoAccess otherwise.
func (a *App) UserInstallation(ctx context.Context, userToken string, installationID int64) (*Installation, error) {
	for page := 1; page <= 20; page++ {
		var out struct {
			Installations []Installation `json:"installations"`
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("/user/installations?per_page=100&page=%d", page), userToken, nil, &out); err != nil {
			return nil, err
		}
		for _, in := range out.Installations {
			if in.ID == installationID {
				return &in, nil
			}
		}
		if len(out.Installations) < 100 {
			break
		}
	}
	return nil, ErrNoAccess
}

// Repository is the subset of GitHub's repository object Prova stores.
type Repository struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

// InstallationRepositories lists the repositories an installation covers.
func (a *App) InstallationRepositories(ctx context.Context, installationID int64) ([]Repository, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	var all []Repository
	for page := 1; page <= 50; page++ {
		var out struct {
			Repositories []Repository `json:"repositories"`
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), tok, nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Repositories...)
		if len(out.Repositories) < 100 {
			break
		}
	}
	return all, nil
}
