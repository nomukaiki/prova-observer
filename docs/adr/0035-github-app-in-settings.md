# 0035. The GitHub App lives in Settings, and an admin of both teams can move it

Status: Accepted (2026-12-13)

## Context
The GitHub App covers a GitHub account or organization, not one application, yet the web UI
offered *Install on GitHub* on every application page, its onboarding step and its
Repositories tab, and nowhere showed which GitHub accounts the team had connected.

ADR 0021 refuses an installation already linked to another team. On a distribution with
many teams that strands people who run more than one team: someone who installed the App
from their first team and later created another got "Connected to another team" from the
new one, with no way to move it short of uninstalling the App on GitHub.

## Decision
- **Settings > GitHub** shows the *GitHub App* section: the
  installations linked to the team (account and how many of the team's repositories each
  connects, `RepositoryService.GetGitHubApp`) and the install button for team admins.
  GitHub returns there (`/github/install?return=/settings/github`). The button looks like
  GitHub's own (black, or light on dark pages, with the GitHub mark).
- The *GitHub Actions* trust policies leave the web UI for now: they are hard to set up and
  an agent publishing through MCP serves the same purpose. The API
  (`AccessService.*TrustPolicy`) and OIDC sign-in stay.
- Application pages no longer offer the install button: the not-connected banner, the
  onboarding step and the Repositories tab link to Settings > GitHub. The per-application
  Automation choices (pull request comment, hand-off, proof check) stay on the application.
- An installation linked to another team **moves** to the team in the state when the person
  is an admin of both teams (and their GitHub account can see it, as before). The old team's
  repositories stop using it. Anyone else is still refused; the page names the team that
  has it only when the person is a member of that team, and links to its address when the
  distribution gives teams one (`api.Options.TeamAddress`).

## Consequences
- One installation still serves one team. A GitHub account cannot be connected to two teams
  at once; moving it turns the App off for the team it leaves.
- Refusals are logged (`github setup: installation linked to another team`) so they can be
  told apart from errors.
