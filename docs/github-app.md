# GitHub App

The App lets Prova read pull request metadata and keep one summary comment per pull
request. Without it, proofs still link to pull requests by URL.

## Create the App

In GitHub → Settings → Developer settings → GitHub Apps → New GitHub App:

- **Webhook URL**: `<PROVA_PUBLIC_URL>/github/webhook`, with a random **webhook secret**.
- **Repository permissions**: Pull requests: *Read and write* (comments on pull requests);
  Metadata: *Read*.
- **Subscribe to events**: Pull request. Installation events are sent automatically.

Generate a private key, then set:

```
PROVA_GITHUB_APP_ID=123456
PROVA_GITHUB_PRIVATE_KEY="-----BEGIN RSA PRIVATE KEY-----\n...\n-----END RSA PRIVATE KEY-----"
PROVA_GITHUB_WEBHOOK_SECRET=...
```

Install the App on the repositories agents work in. Installations are attached to the
deployment's team.

## The comment

```
### Prova: 3 proofs (2 passed, 1 failed)

| Status | Proof | Ran in | Evidence | Data |
|---|---|---|---|---|
| ✅ passed | A valid discount code takes 10% off · Demo agent | preview | 3 | synthetic |
```

It links to each proof in Prova (sign-in required) and never embeds evidence, because
comments on public repositories are public. Updates are debounced for 30 seconds and
skipped when nothing changed. A proof that ran on an older commit than the PR head says so.
