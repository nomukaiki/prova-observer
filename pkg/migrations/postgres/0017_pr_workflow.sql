-- Pull request workflow (ADR 0038): how coding agents open pull requests and when CI runs.
-- The app's mode applies to its repositories; a repository may override it. When the app
-- allows it, Prova writes the effective mode to each repository's Actions variable
-- PR_WORKFLOW through the GitHub App, never over a value someone else set, and records the
-- outcome, so people see when the App lacks the Variables permission.
--
-- A workflow is a built-in one ('ready', 'draft', 'draft-automerge') or the id of one of the
-- team's own workflows (pr_workflows), which the API checks.
ALTER TABLE apps ADD COLUMN pr_workflow text NOT NULL DEFAULT 'ready';

-- Writing PR_WORKFLOW is opt-in per app: until a person turns it on, Prova changes nothing on
-- GitHub and agents still get the mode through MCP.
ALTER TABLE apps ADD COLUMN pr_workflow_variable boolean NOT NULL DEFAULT false;

-- '' follows the app (or 'ready' without one).
ALTER TABLE repositories ADD COLUMN pr_workflow text NOT NULL DEFAULT '';
-- The value last written to PR_WORKFLOW ('' never written), and the error of the last
-- attempt: '' (written), 'no_app' (the App does not cover it), 'no_permission' (the App
-- lacks Variables: read and write), 'kept' (someone else set PR_WORKFLOW on GitHub; Prova
-- left it, and pr_workflow_found holds its value) or another error's text.
ALTER TABLE repositories ADD COLUMN pr_workflow_variable text NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN pr_workflow_error text NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN pr_workflow_found text NOT NULL DEFAULT '';
ALTER TABLE repositories ADD COLUMN pr_workflow_synced_at timestamptz;

-- A team's own workflows, built from the steps' choices: how the agent opens the pull
-- request, who marks a draft ready, and who merges. PR_WORKFLOW carries
-- open_as || ('-automerge' when merge_by = 'auto').
CREATE TABLE pr_workflows (
    id uuid PRIMARY KEY,
    org_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name text NOT NULL,
    open_as text NOT NULL CHECK (open_as IN ('ready', 'draft')),
    ready_by text NOT NULL CHECK (ready_by IN ('', 'user', 'agent')),
    merge_by text NOT NULL CHECK (merge_by IN ('user', 'auto')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((open_as = 'draft') = (ready_by <> ''))
);
CREATE UNIQUE INDEX pr_workflows_org_name ON pr_workflows (org_id, lower(name));
