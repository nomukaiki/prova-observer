# 0021. Install on GitHub returns to Prova

Status: Accepted (2026-12-11); moving between teams and the Settings page: ADR 0035

## Context
Private repositories need Prova's GitHub App (ADR 0017). Installing it meant leaving Prova
for GitHub's install page, and the installation reached the team only by webhook: fine for
the single-team engine, but a distribution hosting many teams on one App cannot tell from a
webhook which team an installation is for. GitHub sends an `installation_id` to the App's
setup or callback URL, but anyone can type one, so it proves nothing by itself.

## Decision
- With the App's OAuth client (`github.App.ClientID`, `ClientSecret`), the web UI's
  **Install on GitHub** opens `/github/install` on the team's origin. Only team admins may use
  it. Prova redirects to `https://github.com/apps/<slug>/installations/new` with a `state`
  that names the team, the person, the origin and the page to return to, signed with the
  deployment's signing key and valid for an hour.
- The App has **Request user authorization (OAuth) during installation** and **Redirect on
  update** on, with callback URL `/github/setup`. GitHub returns there with
  `installation_id`, `setup_action`, `state` and an OAuth `code`. Prova exchanges the code
  for the person's user token and links the installation only if `GET /user/installations`
  lists it. Without a code (GitHub skips the OAuth step when the person already authorized
  the App) Prova sends them through `/login/oauth/authorize` with a new state carrying the
  installation.
- Linking saves the installation for the team named in the state and records every
  repository the installation covers (`GET /installation/repositories`), so the Applications
  page shows them as *Connected* at once, without waiting for the webhook. An installation
  already linked to another team is refused; one installation serves one team.
- `/github/setup` takes its team from the state, not from the request's host, so a
  distribution serves it on one host. The webhook does too: `api.Options.InstallationOrg`
  may answer `store.ErrNotFound`, and installation events then link nothing.
- Without the OAuth client the button opens GitHub's install page as before and the webhook
  links installations to the deployment's team.

## Consequences
- An installation cannot be claimed by guessing its id: the claimant's GitHub account must
  see it, and the team comes from a state only Prova can sign.
- Organizations whose members may only request installs: GitHub returns with
  `setup_action=request`; after an owner approves, an admin uses the button again.
- One installation per team: a GitHub account connected to two teams needs a second App or
  a later change to the schema.
