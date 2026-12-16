package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// The install button (ADR 0021). A team admin opens /github/install on the team's origin;
// Prova sends them to GitHub's install page with a signed state naming the team. GitHub
// sends them back to the App's callback URL, /github/setup, with the installation id, the
// state and an OAuth code. Prova checks with the person's own GitHub token that they can see
// the installation, links it to the team named in the state and records its repositories,
// then returns them to the team's Applications page. A distribution hosting many teams
// serves /github/setup on one host; the state carries the team and its origin.

const installStateTTL = time.Hour

type installState struct {
	Org          uuid.UUID `json:"o"`
	User         uuid.UUID `json:"u,omitempty"`
	Origin       string    `json:"r"`
	Return       string    `json:"p,omitempty"` // path on Origin to come back to`
	Installation int64     `json:"i,omitempty"`
	Expires      int64     `json:"e"`
}

// State purposes: a state signed for one flow is refused by another.
const (
	githubInstallPurpose = "prova github install state"
	slackInstallPurpose  = "prova slack install state"
)

func (s *Server) stateMAC(purpose, payload string) []byte {
	m := hmac.New(sha256.New, s.o.SigningKey)
	m.Write([]byte(purpose + "\x00"))
	m.Write([]byte(payload))
	return m.Sum(nil)
}

func (s *Server) signInstallState(st installState) string {
	return s.signState(githubInstallPurpose, st)
}

func (s *Server) signState(purpose string, st installState) string {
	b, _ := json.Marshal(st)
	p := base64.RawURLEncoding.EncodeToString(b)
	return p + "." + base64.RawURLEncoding.EncodeToString(s.stateMAC(purpose, p))
}

var errBadState = errors.New("invalid or expired install state")

func (s *Server) verifyInstallState(v string, now time.Time) (installState, error) {
	return s.verifyState(githubInstallPurpose, v, now)
}

func (s *Server) verifyState(purpose, v string, now time.Time) (installState, error) {
	var st installState
	p, sig, ok := strings.Cut(v, ".")
	if !ok {
		return st, errBadState
	}
	mac, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(mac, s.stateMAC(purpose, p)) {
		return st, errBadState
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || json.Unmarshal(b, &st) != nil || st.Org == uuid.Nil || st.Origin == "" {
		return st, errBadState
	}
	if now.Unix() > st.Expires {
		return st, errBadState
	}
	return st, nil
}

// installURL is what the web UI's Install button opens: /github/install on this origin when
// the App can link installations itself, else GitHub's install page (the webhook then links
// installations to the deployment's team). Empty without an App or when GitHub does not
// answer.
func (s *Server) installURL(ctx context.Context) string {
	if s.o.GitHub == nil {
		return ""
	}
	if s.o.GitHub.LinksInstalls() {
		return s.publicURL(ctx) + "/github/install"
	}
	u, err := s.o.GitHub.InstallURL(ctx)
	if err != nil {
		s.log.Warn("github app install url", "err", err)
		return ""
	}
	return u
}

// githubInstall sends a signed-in team admin to GitHub's install page.
func (s *Server) githubInstall(w http.ResponseWriter, r *http.Request) {
	p, err := s.o.Auth.Authenticate(r)
	if err != nil {
		s.log.Error("github install: authenticate", "err", err)
		s.installPage(w, http.StatusServiceUnavailable, "Prova is unavailable", "Try again in a moment.", "")
		return
	}
	origin := s.publicURL(r.Context())
	if p == nil {
		if s.o.Auth.Sessions != nil {
			http.Redirect(w, r, s.o.Auth.Sessions.SignInPath()+"?return="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
			return
		}
		s.installPage(w, http.StatusUnauthorized, "Sign in first", "Sign in to Prova, then use Install on GitHub again.", origin)
		return
	}
	if !isTeamAdmin(p) {
		s.installPage(w, http.StatusForbidden, "Ask a team admin", "Only team admins can connect GitHub to this team.", origin)
		return
	}
	u, err := s.o.GitHub.InstallURL(r.Context())
	if err != nil {
		s.log.Error("github install url", "err", err)
		s.installPage(w, http.StatusServiceUnavailable, "GitHub is not answering", "Try again in a moment.", origin)
		return
	}
	state := s.signInstallState(installState{Org: p.OrgID, User: p.UserID, Origin: origin, Return: returnPath(r.URL.Query().Get("return")),
		Expires: time.Now().Add(installStateTTL).Unix()})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u+"?state="+url.QueryEscape(state), http.StatusFound)
}

// githubSetup is the App's callback URL: GitHub returns here after an install, a change of
// repositories (setup_action=update) or the OAuth step.
func (s *Server) githubSetup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	st, err := s.verifyInstallState(q.Get("state"), time.Now())
	if err != nil {
		s.installPage(w, http.StatusBadRequest, "That link has expired", "Open Prova and use Install on GitHub again.", "")
		return
	}
	if q.Get("setup_action") == "request" {
		s.installPage(w, http.StatusOK, "Request sent",
			"An owner of the GitHub organization has to approve the install. Once they have, use Install on GitHub in Prova again.", st.Origin)
		return
	}
	inst := st.Installation
	if v := q.Get("installation_id"); v != "" {
		if inst, err = strconv.ParseInt(v, 10, 64); err != nil || inst <= 0 {
			s.installPage(w, http.StatusBadRequest, "That link is not valid", "Open Prova and use Install on GitHub again.", st.Origin)
			return
		}
	}
	if inst == 0 {
		s.installPage(w, http.StatusBadRequest, "Nothing was installed", "Open Prova and use Install on GitHub again.", st.Origin)
		return
	}
	code := q.Get("code")
	if code == "" {
		// GitHub skips the OAuth step when the App was already authorized, e.g. after a
		// change of repositories. Ask for it, carrying the installation in the state.
		st.Installation = inst
		st.Expires = time.Now().Add(installStateTTL).Unix()
		http.Redirect(w, r, s.o.GitHub.AuthorizeURL(s.signInstallState(st)), http.StatusFound)
		return
	}
	ctx := r.Context()
	userToken, err := s.o.GitHub.ExchangeCode(ctx, code)
	if err != nil {
		s.log.Warn("github setup: code exchange", "err", err)
		s.installPage(w, http.StatusBadRequest, "GitHub did not confirm the install", "Open Prova and use Install on GitHub again.", st.Origin)
		return
	}
	in, err := s.o.GitHub.UserInstallation(ctx, userToken, inst)
	if errors.Is(err, github.ErrNoAccess) {
		s.installPage(w, http.StatusForbidden, "Not your installation", "Your GitHub account cannot see this installation of the App.", st.Origin)
		return
	}
	if err != nil {
		s.log.Error("github setup: installations", "err", err)
		s.installPage(w, http.StatusServiceUnavailable, "GitHub is not answering", "Try again in a moment.", st.Origin)
		return
	}
	if err := s.linkInstallation(ctx, st.Org, st.User, in); err != nil {
		var other *otherTeamError
		if errors.As(err, &other) {
			s.log.Warn("github setup: installation linked to another team", "installation", inst, "team", st.Org, "linked_team", other.org)
			msg := "This GitHub installation of the App (" + in.Account.Login + ") is already connected to another Prova team. " +
				"An admin of that team can connect it here by using Install on GitHub from this team."
			origin := st.Origin
			if other.name != "" {
				msg = "This GitHub installation of the App (" + in.Account.Login + ") is connected to your team " + other.name +
					". Ask an admin of " + other.name + " to use Install on GitHub from this team to move it here, or uninstall the App on GitHub and install it again."
				if other.origin != "" {
					origin = other.origin
				}
			}
			s.installPage(w, http.StatusConflict, "Connected to another team", msg, origin)
			return
		}
		s.log.Error("github setup: link", "installation", inst, "err", err)
		s.installPage(w, http.StatusServiceUnavailable, "Prova is unavailable", "Try again in a moment.", st.Origin)
		return
	}
	s.log.Info("github installation linked", "installation", inst)
	back := st.Return
	if back == "" {
		back = "/" // Applications, the home page
	}
	http.Redirect(w, r, st.Origin+back+"?github=connected", http.StatusFound)
}

// returnPath keeps an application page of the web UI (/apps/<id>…) or Settings > GitHub
// and drops anything else.
func returnPath(p string) string {
	if p == "/settings/github" {
		return p
	}
	if !strings.HasPrefix(p, "/apps") || strings.ContainsAny(p, "?#\\") || strings.Contains(p, "//") || len(p) > 200 {
		return ""
	}
	return p
}

// otherTeamError: the installation is linked to another team. name and origin are set only
// when the person is a member of that team.
type otherTeamError struct {
	org          uuid.UUID
	name, origin string
}

func (e *otherTeamError) Error() string { return "installation belongs to another team" }

// linkInstallation links a verified installation to org and records its repositories. An
// installation linked to another team moves to org when user is an admin of both teams (a
// person who runs several teams, or a team that replaced another); otherwise it stays.
func (s *Server) linkInstallation(ctx context.Context, org, user uuid.UUID, in *github.Installation) error {
	cur, err := s.st.InstallationOrg(ctx, in.ID)
	switch {
	case err == nil && cur != org:
		role, err := s.st.MemberRole(ctx, cur, user)
		switch {
		case errors.Is(err, store.ErrNotFound) || user == uuid.Nil:
			return &otherTeamError{org: cur}
		case err != nil:
			return err
		case role != store.RoleOwner:
			other := &otherTeamError{org: cur}
			if o, err := s.st.GetOrg(ctx, cur); err == nil {
				other.name = o.Name
				if a := s.o.TeamAddress; a != nil && o.Slug != "" {
					other.origin = a.Prefix + o.Slug + a.Suffix
				}
			}
			return other
		}
		if err := s.st.MoveInstallation(ctx, in.ID, cur, org); err != nil {
			return err
		}
		s.log.Info("github installation moved", "installation", in.ID, "from", cur, "to", org)
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return err
	}
	if err := s.st.SaveInstallation(ctx, org, in.ID, in.Account.Login); err != nil {
		return err
	}
	repos, err := s.o.GitHub.InstallationRepositories(ctx, in.ID)
	if err != nil {
		return fmt.Errorf("repositories: %w", err)
	}
	return s.replaceInstallationRepos(ctx, org, in.ID, repos)
}

// syncInstallationRepos records every repository installationID reaches, as GitHub lists
// them (GET /installation/repositories, all pages), and releases the team's repositories it
// no longer reaches. Webhook payloads are not a complete list: an installation on "All
// repositories", or one switched to it, can name only a few repositories or none. When
// GitHub cannot be asked, it records the repositories the payload names.
func (s *Server) syncInstallationRepos(ctx context.Context, org uuid.UUID, installationID int64, payload []github.Repository) error {
	repos, err := s.o.GitHub.InstallationRepositories(ctx, installationID)
	if err != nil {
		s.log.Warn("github installation repositories: using the webhook payload", "installation", installationID, "err", err)
		return s.saveInstallationRepos(ctx, org, installationID, payload)
	}
	return s.replaceInstallationRepos(ctx, org, installationID, repos)
}

// replaceInstallationRepos makes repos the complete list of the team's repositories that
// installationID covers.
func (s *Server) replaceInstallationRepos(ctx context.Context, org uuid.UUID, installationID int64, repos []github.Repository) error {
	if err := s.saveInstallationRepos(ctx, org, installationID, repos); err != nil {
		return err
	}
	keep := make([]int64, 0, len(repos))
	for _, r := range repos {
		keep = append(keep, r.ID)
	}
	n, err := s.st.ReleaseRepositories(ctx, org, installationID, keep)
	if err != nil {
		return err
	}
	s.log.Info("github installation repositories", "installation", installationID, "repositories", len(repos), "released", n)
	return nil
}

func (s *Server) saveInstallationRepos(ctx context.Context, org uuid.UUID, installationID int64, repos []github.Repository) error {
	for _, repo := range repos {
		owner, name, err := store.SplitRepo(repo.FullName)
		if err != nil {
			continue
		}
		if err := s.st.SetRepositoryInstallation(ctx, org, owner, name, repo.ID, installationID, repo.DefaultBranch); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) installPage(w http.ResponseWriter, status int, title, msg, origin string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	link := ""
	if origin != "" {
		link = fmt.Sprintf(`<p><a href="%s/">Back to Prova</a></p>`, html.EscapeString(origin))
	}
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>%s · Prova</title><body style="font:15px system-ui;margin:3rem auto;max-width:36rem;padding:0 1rem"><h1 style="font-size:1.4rem">%s</h1><p>%s</p>%s`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(msg), link)
}
