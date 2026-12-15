# Make CI follow the Prova PR workflow

The repository's Actions variable `PR_WORKFLOW` holds the team's pull request workflow
(`ready`, `draft`, `ready-automerge` or `draft-automerge`): Prova sets it when the application has *Set
PR_WORKFLOW on GitHub* on, otherwise set it by hand. These changes make the repository's
GitHub Actions follow it, so draft pull requests spend no Actions minutes while
an agent iterates on Prova feedback:

| `PR_WORKFLOW` | Agents open | Checks run | Merge |
| --- | --- | --- | --- |
| unset or `ready` | ready for review | on every push | a person |
| `draft` | drafts | none on drafts; all of them once a person marks it **Ready for review**, then on every push | a person |
| `ready-automerge` | ready for review | as `ready` | by itself once every check on its latest commit passed |
| `draft-automerge` | drafts | as `draft` | by itself once every check on its latest commit passed |

A team's own workflows map to these four values; who marks a draft ready (a person, or the
agent once its proof is approved) only changes what the agent does.

A draft push still lists the workflows, with every job skipped: that costs no minutes.

## 1. Gate every pull request workflow

In each workflow that runs on `pull_request`:

- add `ready_for_review` to its types;
- add `concurrency` with `cancel-in-progress`, so a new push cancels the run it supersedes;
- keep (or add) `paths` filters, so a workflow only runs when its files change;
- give **every job** the `if` below. Under `ready` it runs as before (and skips the
  `ready_for_review` event, which the opening push already covered). Under the draft modes
  it runs only once the pull request is not a draft;
- end the workflow with an `auto-merge` job that needs all the others.

```yaml
on:
  pull_request:
    types: [opened, synchronize, reopened, ready_for_review]
    paths: [src/**, package.json, .github/workflows/web.yml, .github/workflows/automerge.yml]

permissions:
  contents: read

concurrency:
  group: ${{ github.workflow }}-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  test:
    # Drafts run nothing while PR_WORKFLOW is draft or draft-automerge.
    if: >-
      !startsWith(vars.PR_WORKFLOW, 'draft') && github.event.action != 'ready_for_review' ||
      startsWith(vars.PR_WORKFLOW, 'draft') && !github.event.pull_request.draft
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: make test

  auto-merge:
    needs: [test]
    if: >-
      !cancelled() && !contains(needs.*.result, 'failure') &&
      endsWith(vars.PR_WORKFLOW, '-automerge') && !github.event.pull_request.draft
    permissions:
      contents: write
      pull-requests: write
      actions: write
      checks: read
    uses: ./.github/workflows/automerge.yml
    # with:
    #   post_merge_workflow: deploy.yml
```

Workflows that run on `push` to the default branch, tags or a schedule stay as they are.

## 2. Add `.github/workflows/automerge.yml`

Each pull request workflow calls it after its own jobs. The last one to finish finds every
check run on the head commit completed and passed (skipped counts as passed) and merges;
the others see checks still running and leave it to that one.

```yaml
name: Auto-merge

# Merges a ready pull request once every check on its latest commit passed, when the
# repository variable PR_WORKFLOW ends in "-automerge" (set by Prova).
# The label "no-auto-merge" keeps a pull request for a manual merge.

on:
  workflow_call:
    inputs:
      post_merge_workflow:
        description: Workflow file to start on the default branch after the merge (a merge made with the workflow token starts no push workflows)
        type: string
        default: ""
      merge_method:
        description: merge, squash or rebase
        type: string
        default: merge

permissions:
  contents: write # merge
  pull-requests: write # comment when the merge is refused
  actions: write # start the post-merge workflow
  checks: read # read the pull request's checks

jobs:
  merge:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - name: Merge when every check passed
        env:
          GH_TOKEN: ${{ github.token }}
          REPO: ${{ github.repository }}
          PR: ${{ github.event.pull_request.number }}
          SHA: ${{ github.event.pull_request.head.sha }}
          POST_MERGE: ${{ inputs.post_merge_workflow }}
          METHOD: ${{ inputs.merge_method }}
        run: |
          set -euo pipefail
          pr="$(gh api "repos/$REPO/pulls/$PR")"
          read -r state draft head base merged <<< "$(jq -r '[.state, .draft, .head.sha, .base.ref, .merged] | @tsv' <<< "$pr")"
          if [ "$state" != open ] || [ "$merged" = true ]; then echo "Pull request is $state."; exit 0; fi
          if [ "$draft" = true ]; then echo "Still a draft."; exit 0; fi
          if [ "$head" != "$SHA" ]; then echo "A newer commit ($head) is being checked."; exit 0; fi
          if jq -e '.labels | any(.name == "no-auto-merge")' <<< "$pr" > /dev/null; then
            echo "Labelled no-auto-merge."; exit 0
          fi

          # Every check run on the commit except the auto-merge jobs themselves.
          checks="$(gh api "repos/$REPO/commits/$SHA/check-runs?per_page=100" \
            --jq '[.check_runs[] | select(.name | test("auto-merge") | not) | {name, status, conclusion}]')"
          echo "$checks" | jq -r '.[] | "\(.name): \(.conclusion // .status)"'
          if jq -e 'any(.status != "completed")' <<< "$checks" > /dev/null; then
            echo "Checks still running: the last workflow to finish merges."; exit 0
          fi
          if jq -e 'any(.conclusion | IN("success", "skipped", "neutral") | not)' <<< "$checks" > /dev/null; then
            echo "A check did not pass: no merge."; exit 0
          fi

          if out="$(gh api -X PUT "repos/$REPO/pulls/$PR/merge" -f merge_method="$METHOD" -f sha="$SHA" 2>&1)"; then
            echo "Merged #$PR."
            echo "### Merged #$PR" >> "$GITHUB_STEP_SUMMARY"
            if [ -n "$POST_MERGE" ]; then gh workflow run "$POST_MERGE" --ref "$base"; fi
            exit 0
          fi
          # Another workflow may have merged it a moment ago.
          if [ "$(gh api "repos/$REPO/pulls/$PR" --jq .merged)" = true ]; then exit 0; fi
          echo "::warning::Could not merge #$PR: $out"
          # GitHub refuses the workflow token a merge that changes .github/workflows, and
          # any merge with conflicts: leave it for a person.
          gh api "repos/$REPO/issues/$PR/comments" -f body="Auto-merge could not merge this pull request, so it needs a manual merge:

          \`\`\`
          $out
          \`\`\`" > /dev/null
```

A post-merge workflow started this way needs `workflow_dispatch` in its `on:`.

## 3. Add `.github/workflows/pr.yml`

So that a pull request whose changes match no other workflow's paths (docs, say) can still
merge by itself:

```yaml
name: PR

on:
  pull_request:
    types: [opened, synchronize, reopened, ready_for_review]

permissions:
  contents: read

concurrency:
  group: ${{ github.workflow }}-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  auto-merge:
    if: endsWith(vars.PR_WORKFLOW, '-automerge') && !github.event.pull_request.draft
    permissions:
      contents: write
      pull-requests: write
      actions: write
      checks: read
    uses: ./.github/workflows/automerge.yml
```

## Notes

- Auto-merge leaves a pull request alone when it is a draft, has a newer commit still being
  checked, any check failed or was cancelled, or it has the label `no-auto-merge`.
- GitHub refuses the workflow token a merge that changes `.github/workflows/`, and any merge
  with conflicts: auto-merge then comments on the pull request for a manual merge. The pull
  request that adds these files is one of them.
- Branch protection that requires reviews also stops the merge; it then comments the same way.
- Agents do not read `PR_WORKFLOW` (cloud sessions cannot reach the Actions API): they ask
  Prova with `get_workflow`, which returns the same value as `mode` with instructions.
