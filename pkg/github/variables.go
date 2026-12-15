package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// WorkflowVariable is the Actions repository variable that makes a repository's pull
// request workflows follow Prova's pull request workflow (ADR 0038).
const WorkflowVariable = "PR_WORKFLOW"

// ErrNoVariablesPermission means the App may not write Actions variables: its owner has
// not added "Variables: Read and write", or the installation has not accepted it.
var ErrNoVariablesPermission = errors.New("github: the App lacks the Variables permission")

// SetRepositoryVariable creates or updates an Actions variable of a repository.
func (a *App) SetRepositoryVariable(ctx context.Context, installationID int64, repo, name, value string) error {
	tok, err := a.InstallationToken(ctx, installationID)
	if err != nil {
		return err
	}
	body := map[string]string{"name": name, "value": value}
	err = a.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/actions/variables/%s", repo, name), tok, body, nil)
	if status(err) == http.StatusNotFound {
		err = a.do(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/actions/variables", repo), tok, body, nil)
		if status(err) == http.StatusConflict { // created a moment ago by another write
			err = a.do(ctx, http.MethodPatch, fmt.Sprintf("/repos/%s/actions/variables/%s", repo, name), tok, body, nil)
		}
	}
	if status(err) == http.StatusForbidden {
		return fmt.Errorf("%w: %v", ErrNoVariablesPermission, err)
	}
	return err
}

func status(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}
