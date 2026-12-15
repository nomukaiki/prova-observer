-- Pull request workflow (ADR 0038): how coding agents open pull requests and when CI runs.
-- The app's mode applies to its repositories; a repository may override it. Prova writes the
-- effective mode to each repository's Actions variable PR_WORKFLOW through the GitHub App and
-- records the outcome, so people see when the App lacks the Variables permission.
ALTER TABLE apps ADD COLUMN pr_workflow text NOT NULL DEFAULT 'ready'
    CHECK (pr_workflow IN ('ready', 'draft', 'draft-automerge'));

-- '' follows the app (or 'ready' without one).
ALTER TABLE repositories ADD COLUMN pr_workflow text NOT NULL DEFAULT ''
    CHECK (pr_workflow IN ('', 'ready', 'draft', 'draft-automerge'));
-- The value last written to PR_WORKFLOW ('' never written), and the error of the last
-- attempt: '' (written), 'no_app' (the App does not cover it), 'no_permission' (the App
-- lacks Variables: read and write) or another error's text.
ALTER TABLE repositories ADD COLUMN pr_workflow_variable text NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN pr_workflow_error text NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN pr_workflow_synced_at timestamptz;
