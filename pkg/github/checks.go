package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// PullRequestFiles lists the paths a pull request changes (GitHub returns at most 3000).
func (a *App) PullRequestFiles(ctx context.Context, installationID int64, repo string, number int) ([]string, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	var paths []string
	for page := 1; page <= 30; page++ {
		var files []struct {
			Filename string `json:"filename"`
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/files?per_page=100&page=%d", repo, number, page), tok, nil, &files); err != nil {
			return nil, err
		}
		for _, f := range files {
			paths = append(paths, f.Filename)
		}
		if len(files) < 100 {
			break
		}
	}
	return paths, nil
}

// ErrNotFound is returned by RepoFile when the file does not exist at that commit.
var ErrNotFound = errors.New("github: not found")

// RepoFile reads a file of the repository at ref. It needs the App's Contents (read)
// permission; without it GitHub answers 403 or 404.
func (a *App) RepoFile(ctx context.Context, installationID int64, repo, path, ref string) ([]byte, error) {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	var out struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	err = a.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, path, url.QueryEscape(ref)), tok, nil, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if out.Encoding != "base64" {
		return nil, fmt.Errorf("github: %s: unexpected encoding %q", path, out.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
}

// CheckRun is a completed check run on a commit.
type CheckRun struct {
	Name       string
	HeadSHA    string
	Conclusion string // success, neutral, failure
	Title      string
	Summary    string // Markdown
	DetailsURL string
}

// CreateCheckRun reports a completed check on a commit. It needs the App's Checks (write)
// permission.
func (a *App) CreateCheckRun(ctx context.Context, installationID int64, repo string, c CheckRun) error {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return err
	}
	body := map[string]any{
		"name": c.Name, "head_sha": c.HeadSHA, "status": "completed", "conclusion": c.Conclusion,
		"output": map[string]string{"title": c.Title, "summary": c.Summary},
	}
	if c.DetailsURL != "" {
		body["details_url"] = c.DetailsURL
	}
	return a.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/check-runs", repo), tok, body, nil)
}

// findComment returns the id of the pull request's comment that starts with Marker, or 0.
func (a *App) findComment(ctx context.Context, tok, repo string, number int) (int64, error) {
	for page := 1; page <= 10; page++ {
		var comments []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=100&page=%d", repo, number, page), tok, nil, &comments); err != nil {
			return 0, err
		}
		for _, c := range comments {
			if strings.HasPrefix(c.Body, Marker) {
				return c.ID, nil
			}
		}
		if len(comments) < 100 {
			break
		}
	}
	return 0, nil
}
