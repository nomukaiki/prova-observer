# GitHub App

The App lets Prova read pull request metadata, keep one summary comment per pull request,
and check that pull requests which change UI paths have a proof. Without it, proofs still
link to pull requests by URL.

## Create the App

In GitHub → Settings → Developer settings → GitHub Apps → New GitHub App:

- **Webhook URL**: `<PROVA_PUBLIC_URL>/github/webhook`, with a random **webhook secret**.
- **Repository permissions**: Pull requests: *Read and write* (comments on pull requests);
  Checks: *Read and write* (the *Prova proofs* check); Contents: *Read-only* (reads
  `.prova.yml`); Variables: *Read and write* (sets `PR_WORKFLOW`, see
  [pr-workflow.md](pr-workflow.md)); Metadata: *Read*.
- **Subscribe to events**: Pull request. Installation events are sent automatically.

Generate a private key, then set:

```
PROVA_GITHUB_APP_ID=123456
PROVA_GITHUB_PRIVATE_KEY="-----BEGIN RSA PRIVATE KEY-----\n...\n-----END RSA PRIVATE KEY-----"
PROVA_GITHUB_WEBHOOK_SECRET=...
```

Install the App on the repositories agents work in. Installations are attached to the
deployment's team. On every installation event Prova asks GitHub for the installation's full
list of repositories (webhook payloads for *All repositories* name only a few), and a pull
request in a repository it has not seen yet records that repository too.

### Firewall

GitHub must reach `<PROVA_PUBLIC_URL>/github/webhook` over HTTPS (POST). Behind a firewall,
allow inbound requests to that path from GitHub's webhook addresses (the `hooks` list at
https://api.github.com/meta), and outbound HTTPS from Prova to `api.github.com`. Settings >
GitHub shows the exact URL and when the last event from GitHub arrived; redeliver one from
the App's *Advanced → Recent deliveries* to check (ADR 0048). Without the webhook,
installations are never linked, so Prova posts no comments or review hand-offs and runs no
proof check.

### Missed events

GitHub does not retry an event it could not deliver, for example while Prova restarts for an
upgrade. A minute after it starts and then every 10 minutes, the worker asks GitHub which
deliveries failed and has it send them again, up to three times each (ADR 0060). After a
start it looks three days back.

### Optional: Install on GitHub returns to Prova

By default *Install on GitHub* opens GitHub's install page in a new tab and the webhook
attaches the installation. To bring people back to Prova after they pick repositories, in
the App's settings:

- **Callback URL**: `<PROVA_PUBLIC_URL>/github/setup`
- tick **Request user authorization (OAuth) during installation** and **Redirect on update**
- generate a client secret, then set:

```
PROVA_GITHUB_CLIENT_ID=Iv23...
PROVA_GITHUB_CLIENT_SECRET=...
```

The button is in Settings > GitHub, which also lists the GitHub accounts connected to the
team. Only team admins see it. Prova checks with the installer's own GitHub token that they
can see the installation, records its repositories and returns them to Settings > GitHub
(ADR 0021, ADR 0035).

An existing App needs the Checks and Contents permissions added (GitHub → the App →
Permissions & events); each installation's owner then accepts the new permissions. Until
then Prova skips the check run and uses the default UI paths, and still posts the comment.

## Review hand-off

When a person approves a proof, requests changes on it or rejects it, *Post on PR* in the
proof's hand-off posts the outcome for the coding agent as a new comment on its open pull
requests, so an agent watching them picks up the review; the application's automation *Post
the review on pull requests* does it on its own (ADR 0031). The comment links to the proof
and never repeats the review note or comments. It needs no permission beyond
*Pull requests: write*.

## Pull request state

Prova stores whether each pull request with proofs is open, a draft, merged or closed, and
the proofs list moves proofs to *Merged* or *Closed* once all their pull requests are
(ADR 0015). The *Pull request* webhook keeps the state current. In case a webhook is missed,
the worker also re-syncs unmerged pull requests every 10 minutes
(`PROVA_PR_REFRESH_INTERVAL`). Without the App, public repositories are synced through
GitHub's anonymous API, up to 8 pull requests per refresh (`PROVA_PR_REFRESH_PUBLIC`;
`-1` turns this off); private repositories need the App. The Applications page shows each
repository as *Connected*, *Public, states only* or *Not connected* (ADR 0017).

## The comment

```
### Prova: 3 proofs (2 passed, 1 failed)

| Status | Proof | Ran in | Evidence | Data |
|---|---|---|---|---|
| ✅ passed | A valid discount code takes 10% off · Demo agent | preview | 3 | synthetic |
```

It links to each proof in Prova (sign-in required) and never embeds evidence, because
comments on public repositories are public. Agents add their own Proof section to the pull
request description on every repository, with synthetic screenshots embedded (ADR 0016),
so reviewers see proofs where the App is not installed too. Updates are debounced for 30 seconds and
skipped when nothing changed. A proof that ran on an older commit than the PR head says so.

## The proof check

On every push to a pull request (opened, reopened, synchronize, ready for review) and
whenever its proofs change, Prova reports a **Prova proofs** check run on the head commit:

| The pull request | Check |
|---|---|
| changes no UI paths | ✅ success |
| changes UI paths and has a proof | ✅ success |
| changes UI paths and has no proof | neutral (`remind`, the default) or ❌ failure (`block`) |

With no proof, Prova's comment says which UI paths changed and asks for one. Once a proof is
linked, the same comment becomes the proofs summary above. Make the check required in branch
protection to enforce proofs.

UI paths and the mode come from `.prova.yml` at the repository root, read at the head
commit. The Claude Code plugin's hook reads the same file before an agent opens a pull
request.

```yaml
proof_check: remind   # remind | block | off (off: no check and no comment)
ui_paths:             # replaces the defaults
  - "web/src/**"
  - "!web/src/gen/**"
extra_ui_paths:       # adds to the defaults instead
  - "emails/templates/**"
```

Globs are relative to the repository root: `*` stays within a folder, `**` crosses folders,
`?` is one character, and a leading `!` excludes. The defaults
([pkg/proofcheck/default-ui-paths.txt](../pkg/proofcheck/default-ui-paths.txt)) cover
components, pages, routes, screens, styles and templates of common web, server-rendered and
mobile frameworks, and leave out tests, stories and generated code.

## PR workflow variable

When an application has *Set PR_WORKFLOW on GitHub* on (Applications → the app → PR
workflow; off by default), Prova writes the Actions repository variable `PR_WORKFLOW` on each
of its repositories when the setting changes, when a repository joins the application and
when the App is installed on it, never over a value someone else set (ADR 0038).
That needs the **Variables: Read and write** repository permission. An existing App needs it
added (GitHub → the App → Permissions & events); each installation's owner then accepts it,
which sends Prova an `installation` event that writes the variable again. Until then the PR
workflow page shows *Needs Variables permission* on each repository.
