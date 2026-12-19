package api

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	provav1 "github.com/nomukaiki/prova-observer/gen/go/prova/v1"
	"github.com/nomukaiki/prova-observer/pkg/store"
)

// link links proofID to a pull request and schedules metadata sync and the PR comment.
func (s *Server) link(ctx context.Context, proofID uuid.UUID, owner, name string, number int, commit string) (store.PullRequest, error) {
	p := principal(ctx)
	if !p.AllowsRepository(owner + "/" + name) {
		return store.PullRequest{}, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may not link proofs to "+owner+"/"+name))
	}
	repo, err := s.st.EnsureRepository(ctx, p.OrgID, owner, name)
	if err != nil {
		return store.PullRequest{}, storeErr(err, "repository")
	}
	prID, err := s.st.EnsurePullRequest(ctx, p.OrgID, repo, number)
	if err != nil {
		return store.PullRequest{}, storeErr(err, "pull request")
	}
	if err := s.st.Link(ctx, proofID, repo.ID, &prID, commit); err != nil {
		return store.PullRequest{}, storeErr(err, "link")
	}
	if s.o.GitHub != nil {
		if err := s.st.Enqueue(ctx, store.JobSyncPR, prID.String(), map[string]string{"pull_request_id": prID.String()}, 0); err != nil {
			s.log.Warn("enqueue pr sync", "err", err)
		}
	}
	s.enqueueComment(ctx, prID)
	pr, err := s.st.GetPullRequest(ctx, p.OrgID, repo.Owner, repo.Name, number)
	return pr, storeErr(err, "pull request")
}

// ListRepositories implements RepositoryService.
func (s *Server) ListRepositories(ctx context.Context, _ *connect.Request[provav1.ListRepositoriesRequest]) (*connect.Response[provav1.ListRepositoriesResponse], error) {
	repos, err := s.st.ListRepositories(ctx, principal(ctx).OrgID)
	if err != nil {
		return nil, storeErr(err, "repositories")
	}
	out := &provav1.ListRepositoriesResponse{}
	for _, r := range repos {
		out.Repositories = append(out.Repositories, toRepository(r))
	}
	return connect.NewResponse(out), nil
}

// GetGitHubApp implements RepositoryService: the team's installations of the GitHub App,
// shown in Settings > GitHub.
func (s *Server) GetGitHubApp(ctx context.Context, _ *connect.Request[provav1.GetGitHubAppRequest]) (*connect.Response[provav1.GetGitHubAppResponse], error) {
	list, err := s.st.ListInstallations(ctx, principal(ctx).OrgID)
	if err != nil {
		return nil, storeErr(err, "github installations")
	}
	out := &provav1.GetGitHubAppResponse{InstallUrl: s.installURL(ctx)}
	// A deployment that runs its own App for its one team shows where GitHub calls it, so its
	// firewall can let GitHub in. A hosting service that picks teams for installations runs
	// the App itself; its teams have nothing to open (ADR 0048).
	if s.o.InstallationOrg == nil {
		out.WebhookUrl = s.publicURL(ctx) + "/github/webhook"
		last, err := s.st.LastGitHubWebhook(ctx)
		if err != nil {
			return nil, storeErr(err, "github webhook")
		}
		if !last.IsZero() {
			out.LastWebhookTime = tsp(&last)
		}
	}
	for _, in := range list {
		out.Installations = append(out.Installations, &provav1.GitHubInstallation{AccountLogin: in.AccountLogin, RepositoryCount: int32(in.RepositoryCount)})
	}
	return connect.NewResponse(out), nil
}

// LinkPullRequest implements RepositoryService.
func (s *Server) LinkPullRequest(ctx context.Context, req *connect.Request[provav1.LinkPullRequestRequest]) (*connect.Response[provav1.LinkPullRequestResponse], error) {
	m := req.Msg
	owner, name, n, err := prRef(m.GetPullRequest())
	if err != nil {
		return nil, err
	}
	id, err := parseID("proof_id", m.GetProofId())
	if err != nil {
		return nil, err
	}
	p := principal(ctx)
	if _, err := s.loadWritable(ctx, id.String()); err != nil {
		return nil, err
	}
	pr, err := s.link(ctx, id, owner, name, n, m.GetCommitSha())
	if err != nil {
		return nil, err
	}
	s.st.Audit(ctx, p.OrgID, string(p.Kind), p.ID, "proof.link", id.String(), map[string]any{"pull_request": pr.URL})
	return connect.NewResponse(&provav1.LinkPullRequestResponse{PullRequest: toPullRequest(pr)}), nil
}

// UnlinkPullRequest implements RepositoryService.
func (s *Server) UnlinkPullRequest(ctx context.Context, req *connect.Request[provav1.UnlinkPullRequestRequest]) (*connect.Response[provav1.UnlinkPullRequestResponse], error) {
	m := req.Msg
	owner, name, n, err := prRef(m.GetPullRequest())
	if err != nil {
		return nil, err
	}
	pr, err := s.loadWritable(ctx, m.GetProofId())
	if err != nil {
		return nil, err
	}
	p := principal(ctx)
	if !p.AllowsRepository(owner + "/" + name) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this credential may not change links to "+owner+"/"+name))
	}
	repo, err := s.st.FindRepository(ctx, p.OrgID, owner, name)
	if err != nil {
		return nil, storeErr(err, "repository")
	}
	got, err := s.st.GetPullRequest(ctx, p.OrgID, owner, name, n)
	if err != nil {
		return nil, storeErr(err, "pull request")
	}
	if err := s.st.Unlink(ctx, pr.ID, repo.ID, &got.ID); err != nil {
		return nil, storeErr(err, "link")
	}
	s.enqueueComment(ctx, got.ID)
	return connect.NewResponse(&provav1.UnlinkPullRequestResponse{}), nil
}

// GetPullRequest implements RepositoryService.
func (s *Server) GetPullRequest(ctx context.Context, req *connect.Request[provav1.GetPullRequestRequest]) (*connect.Response[provav1.GetPullRequestResponse], error) {
	owner, name, n, err := prRef(req.Msg.GetPullRequest())
	if err != nil {
		return nil, err
	}
	pr, err := s.st.GetPullRequest(ctx, principal(ctx).OrgID, owner, name, n)
	if err != nil {
		return nil, storeErr(err, "pull request")
	}
	return connect.NewResponse(&provav1.GetPullRequestResponse{PullRequest: toPullRequest(pr)}), nil
}

// ListPullRequests implements RepositoryService.
func (s *Server) ListPullRequests(ctx context.Context, req *connect.Request[provav1.ListPullRequestsRequest]) (*connect.Response[provav1.ListPullRequestsResponse], error) {
	var owner, name string
	if r := req.Msg.GetRepository(); r != "" {
		var err error
		if owner, name, err = store.SplitRepo(r); err != nil {
			return nil, invalid("repository must be OWNER/REPO")
		}
	}
	rd, err := s.reader(ctx)
	if err != nil {
		return nil, err
	}
	prs, err := s.st.ListPullRequests(ctx, principal(ctx).OrgID, owner, name, req.Msg.GetPageSize(), rd)
	if err != nil {
		return nil, storeErr(err, "pull requests")
	}
	out := &provav1.ListPullRequestsResponse{}
	for _, pr := range prs {
		out.PullRequests = append(out.PullRequests, toPullRequest(pr))
	}
	return connect.NewResponse(out), nil
}
