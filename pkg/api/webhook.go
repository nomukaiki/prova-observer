package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/nomukaiki/prova-observer/pkg/github"
	"github.com/nomukaiki/prova-observer/pkg/store"
	"github.com/nomukaiki/prova-observer/pkg/worker"
)

// checkDelay lets a burst of pushes settle before the proof check reads the pull request.
const checkDelay = 15 * time.Second

// lateEvent is the age from which a pull_request event may no longer say how the pull
// request is now: GitHub sends events within seconds, and older ones were delivered again.
const lateEvent = 2 * time.Minute

type ghRepo = github.Repository

type ghEvent struct {
	Action       string `json:"action"`
	Installation struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
		} `json:"account"`
	} `json:"installation"`
	Repositories        []ghRepo `json:"repositories"`
	RepositoriesAdded   []ghRepo `json:"repositories_added"`
	RepositoriesRemoved []ghRepo `json:"repositories_removed"`
	Repository          ghRepo   `json:"repository"`
	PullRequest         struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		State  string `json:"state"`
		URL    string `json:"html_url"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
		Head struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
		MergedAt  *time.Time `json:"merged_at"`
		UpdatedAt time.Time  `json:"updated_at"`
		Draft     bool       `json:"draft"`
	} `json:"pull_request"`
}

// webhook receives GitHub App events: installations (which repositories the App covers),
// pull request changes (title, state, head commit) for pull requests with proofs, and
// pushes to any pull request, which schedule its proof check.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.o.GitHub.VerifySignature(body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	// Settings > GitHub shows that GitHub gets through (ADR 0048).
	if err := s.st.SawGitHubWebhook(r.Context()); err != nil {
		s.log.Warn("record github webhook", "err", err)
	}
	var ev ghEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "bad payload", http.StatusBadRequest)
		return
	}
	if err := s.handleEvent(r, r.Header.Get("X-GitHub-Event"), &ev); err != nil {
		s.log.Error("github webhook", "event", r.Header.Get("X-GitHub-Event"), "err", err)
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) installationOrg(r *http.Request, ev *ghEvent, create bool) (uuid.UUID, error) {
	ctx := r.Context()
	org, err := s.st.InstallationOrg(ctx, ev.Installation.ID)
	if err == nil || !create || !errors.Is(err, store.ErrNotFound) {
		return org, err
	}
	if s.o.InstallationOrg != nil {
		org, err = s.o.InstallationOrg(ctx, r, ev.Installation.ID, ev.Installation.Account.Login)
	} else {
		org, err = s.o.ResolveOrganization(r)
	}
	if err != nil {
		return uuid.Nil, err
	}
	return org, s.st.SaveInstallation(ctx, org, ev.Installation.ID, ev.Installation.Account.Login)
}

func (s *Server) handleEvent(r *http.Request, event string, ev *ghEvent) error {
	ctx := r.Context()
	switch event {
	case "installation":
		if ev.Action == "deleted" || ev.Action == "suspend" {
			return s.st.DeleteInstallation(ctx, ev.Installation.ID)
		}
		org, err := s.installationOrg(r, ev, true)
		if errors.Is(err, store.ErrNotFound) {
			return nil // not linked to a team yet (ADR 0021)
		}
		if err != nil {
			return err
		}
		if err := s.syncInstallationRepos(ctx, org, ev.Installation.ID, ev.Repositories); err != nil {
			return err
		}
		// New installation, or new permissions accepted (Variables, ADR 0038): write the
		// pull request workflow wherever it is chosen or failed before.
		return s.writeInstallationWorkflows(ctx, ev.Installation.ID)
	case "installation_repositories":
		org, err := s.installationOrg(r, ev, true)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Switching to "All repositories" names few of them or none in repositories_added,
		// and removals need the full list too: ask GitHub for it.
		if err := s.syncInstallationRepos(ctx, org, ev.Installation.ID, ev.RepositoriesAdded); err != nil {
			return err
		}
		return s.writeInstallationWorkflows(ctx, ev.Installation.ID)
	case "pull_request":
		org, err := s.installationOrg(r, ev, false)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		owner, name, err := store.SplitRepo(ev.Repository.FullName)
		if err != nil {
			return nil
		}
		// The installation reaches this repository even when no installation event named it
		// (a repository created under "All repositories", an event missed): record it.
		if repo, err := s.st.FindRepository(ctx, org, owner, name); ev.Repository.ID != 0 && (err != nil || repo.InstallationID != ev.Installation.ID) {
			if err := s.st.SetRepositoryInstallation(ctx, org, owner, name, ev.Repository.ID, ev.Installation.ID, ev.Repository.DefaultBranch); err != nil {
				return err
			}
		}
		// An event delivered again (ADR 0060) carries the pull request as it was then. Take
		// from it only which pull request changed, and read the rest from GitHub.
		late := !ev.PullRequest.UpdatedAt.IsZero() && time.Since(ev.PullRequest.UpdatedAt) > lateEvent
		head := ev.PullRequest.Head.SHA
		if late {
			head = "" // the check looks up the current head
		}
		switch ev.Action {
		case "opened", "reopened", "synchronize", "ready_for_review":
			// Every pull request in an installed repository gets the proof check, with or
			// without proofs: it is what reminds people about the ones without.
			worker.EnqueueCheck(ctx, s.st, worker.CheckPayload{OrgID: org, InstallationID: ev.Installation.ID,
				Repository: ev.Repository.FullName, Number: ev.PullRequest.Number, HeadSHA: head}, checkDelay)
		}
		pr, err := s.st.GetPullRequest(ctx, org, owner, name, ev.PullRequest.Number)
		if errors.Is(err, store.ErrNotFound) {
			return nil // no proofs on this pull request
		}
		if err != nil {
			return err
		}
		if late {
			if err := s.st.Enqueue(ctx, store.JobSyncPR, pr.ID.String(), map[string]string{"pull_request_id": pr.ID.String()}, 0); err != nil {
				return err
			}
			if ev.Action == "synchronize" {
				s.enqueueComment(ctx, pr.ID)
			}
			return nil
		}
		// closed (merged or not), converted_to_draft, ready_for_review and the rest all carry
		// the current state, which moves the pull request's proofs between folders.
		state := github.PullRequestState(ev.PullRequest.State, ev.PullRequest.Draft, ev.PullRequest.MergedAt)
		if err := s.st.UpdatePullRequestMeta(ctx, pr.ID, store.PullRequestMeta{
			Title: ev.PullRequest.Title, State: state, AuthorLogin: ev.PullRequest.User.Login, HeadRef: ev.PullRequest.Head.Ref,
			HeadSHA: ev.PullRequest.Head.SHA, BaseRef: ev.PullRequest.Base.Ref, URL: ev.PullRequest.URL, MergedAt: ev.PullRequest.MergedAt,
		}); err != nil {
			return err
		}
		if ev.Action == "synchronize" {
			s.enqueueComment(ctx, pr.ID) // the comment shows which proofs ran on an older commit
		}
	}
	return nil
}

// writeInstallationWorkflows writes PR_WORKFLOW on the repositories an installation covers
// (ADR 0038), skipping those on the default that never had it.
func (s *Server) writeInstallationWorkflows(ctx context.Context, installationID int64) error {
	orgs, ids, err := s.st.InstallationRepositoryIDs(ctx, installationID)
	if err != nil {
		return err
	}
	byOrg := map[uuid.UUID][]uuid.UUID{}
	for i, o := range orgs {
		byOrg[o] = append(byOrg[o], ids[i])
	}
	for o, list := range byOrg {
		s.writeWorkflows(ctx, o, uuid.Nil, list, nil)
	}
	return nil
}
