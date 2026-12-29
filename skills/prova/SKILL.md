---
name: prova
description: Use after any change to UI, pages, routes, screens or user-visible behaviour, before opening or reporting a PR as ready, or, for work without a git repository, before calling it done. Capture and publish a Prova proof (scenario run for real, screenshots and evidence) and add a Proof section with it to the PR description.
---

# Prove your change with Prova

Prova is where you publish proof that a change works: a test scenario with evidence,
linked to the pull request. Reviewers read the proofs instead of re-running your checks.
You use it through the `prova` MCP server (or over HTTP, see the end).

## When

Any change that affects UI or user-visible behaviour is not ready until a Prova proof is
published and linked in the PR, with a Proof section in the PR description. That covers components, pages, routes, screens, styles,
copy, and API, CLI or data behaviour someone could check by hand. Publish the proof
before you open the pull request or report it as ready, not when someone asks for one.
Publish one proof per scenario; a pull request usually has 1–5. Skip pure refactors with
no observable change and say so in the pull request.

## Without a repository

Some work has no git repository: a website or a design you build in a conversation, for
example. Prova works the same way, with these differences:

1. Find the application with `list_applications`; `without_repository` marks one whose work has
   no repository. Set `app` to its id on `create_proof`.
2. There is no commit and no pull request, so leave `commit_sha` and `pull_requests` out. Set
   `version` to a name for what you tested ("v3", "Homepage, second draft") and
   `environment.url` to the link where people can open it, when there is one.
3. Open the page for real and capture it. If you can't open or capture it yourself, attach the
   page as a `file`, set the status to `blocked` and say what to check. Never mark it `passed`.
4. After `set_proof_status`, give the person the proof's link and ask them to review it in
   Prova. Read the verdict with `wait_for_review`, or with `get_proof` when they are back.
5. An approval finishes the change. Answer changes requested or a rejection with a new proof
   that supersedes the old one and names the new version.
6. When you pick the work up again, look for proofs sent back since: `list_proofs` with the
   `app` and `review` set to `changes_requested`, then `rejected`. Skip those that already have
   `superseded_by`.

If the work gets a repository later, call `connect_repository` and follow the rest of this
skill from then on.

## Pull request workflow

Before opening a pull request, call `get_workflow` with the repository (`owner/name`) and
follow the `instructions` it returns. The team chooses the workflow in Prova, per
application or repository: a built-in one (`ready`, `draft`, `draft-automerge`) or one
the team built. Its step choices:

- `open_as`: `ready` (ready for review, as usual; CI runs on every push) or `draft`. Drafts
  run no CI, so run the checks and the build locally, publish proofs from your machine and
  push each feedback round to the draft.
- `ready_by` (drafts): `user` (never mark it ready yourself) or `agent` (mark it ready
  yourself once its proof is approved in Prova, never before).
- `merge_by`: `user` (a person merges) or `auto` (it merges itself once every check on its
  latest commit has passed). Never merge it yourself.

## How

1. **Create the scenario** with `create_proof`: a title that names the behaviour, the
   preconditions, numbered steps (action and expected result each), the overall expected
   result, where it ran (`local`, `preview` with the URL people can open, or `ci`), the
   commit, and the pull request (`owner/name#123` or its URL). When CLAUDE.md or AGENTS.md
   has a "Prova app for this repository" line, set `app` to the id it gives, so the proof
   goes to that application.
2. **Run it for real.** Do the steps against the running app. Don't describe what should
   happen; record what did happen.
3. **Attach evidence** to the step it shows:
   - screenshots and small files (up to 8 MiB) with `add_evidence` (base64 content);
   - API calls with `add_evidence` kind `http_exchange` (method, URL, status, bodies;
     never include credentials — Authorization and Cookie headers are dropped anyway);
   - logs and short explanations with `add_evidence` kind `log` or `note`;
   - videos and large files with `start_upload`, then run the command it returns (the
     `prova upload` CLI or curl). It resumes if interrupted; check with `get_upload_status`.
   - **Videos are tagged with their steps.** While recording a flow, note the time before
     each action, in seconds from the start of the recording, and send them as `markers`
     (`at_seconds`, a `title` naming the action such as "Click Delete account", and the
     proof `step` it shows) with `add_evidence` or `start_upload`. A video needs at least
     two markers (the screen it starts on and each action or result), or Prova refuses it;
     fix an attached video's steps with `set_video_markers`. Reviewers see the markers on
     the video's timeline, jump between steps, slow playback down and pause at each step.
   - **Record at a person's pace.** A reviewer watches the video at normal speed, so don't
     let automation race through it: wait about 1 s before each action, click and type
     visibly, and keep each result on screen for 2 s or more. Prova warns when two markers
     are less than 1.5 s apart. With Playwright:

     ```js
     const browser = await chromium.launch({ slowMo: 300 });
     const context = await browser.newContext({ recordVideo: { dir: "videos" } });
     const page = await context.newPage();
     const t0 = Date.now(), markers = [];
     const step = async (title, n, action) => {
       await page.waitForTimeout(1000); // let the viewer see the screen first
       markers.push({ at_seconds: (Date.now() - t0) / 1000, title, step: n });
       await action();
       await page.waitForTimeout(2000); // keep the result on screen
     };
     await step("Settings open", 1, () => page.goto(url + "/settings"));
     await step("Type the team name", 1, () => page.getByLabel("Name").pressSequentially("Acme", { delay: 80 }));
     await step("Click Save", 2, () => page.getByRole("button", { name: "Save" }).click());
     await context.close(); // the video is written on close
     ```
   - **Explain the video with subtitles.** Send `captions` with it (`at_seconds`, `kind`,
     `text`); Prova shows them under the picture and refuses a video without them. Talk to a
     reviewer who has not read the code, in this order:
     1. `goal`, first and before anything happens: what you are trying to achieve.
     2. `action`, before each action that matters: what you are about to do, and why.
     3. `expect`: what should happen when you do it.
     4. `problem`, only where something is not as expected: what happened instead, and why if
        you know. Never leave a surprise in the video unexplained.

     Say what the marker title does not: "The old address should stop working at once", not
     "Click Save". One or two short sentences each, at most 200 characters. A caption shows
     until the next one starts, so pause long enough to read it: about 1 s for every 17
     characters. Prova warns about captions that go by too fast. With the recipe above:

     ```js
     const captions = [];
     const say = async (kind, text) => {
       captions.push({ at_seconds: (Date.now() - t0) / 1000, kind, text });
       await page.waitForTimeout(Math.max(2000, text.length * 60)); // time to read it
     };
     await say("goal", "A team admin should be able to rename the team without losing its address.");
     await say("action", "I'll change the name to Acme and save.");
     await say("expect", "The new name shows at the top. The address below it stays the same.");
     await step("Click Save", 2, () => page.getByRole("button", { name: "Save" }).click());
     // Only if that is what the recording shows:
     await say("problem", "The address changed too. Saving the name rebuilds the address from it.");
     ```

     Plan the goal, actions and expectations before you record. Watch the result before you
     write a `problem`, and never describe something the video does not show. For a video you
     already have, `set_video_captions` adds or replaces its subtitles.
4. **Flag the data.** Set `data_source: synthetic` on every item that only uses test,
   seeded or fake data. Anything not flagged makes the whole proof "possibly sensitive".
   Use `production` if real customer data is visible, and prefer re-recording with
   synthetic data.
5. **Set the result** with `set_proof_status`: `passed`, `failed` (say what broke) or
   `blocked` (say what stopped you). A failed proof is useful: publish it and fix the bug.
6. **Add a Proof section to the pull request description.** `set_proof_status` returns
   `pull_request_section`: Markdown that starts with `## Proof` and holds each proof's link
   and status, its screenshots embedded and its videos linked. Put it in the description
   (`gh pr create --body`, or edit the existing description), replacing any earlier
   `## Proof` section, and refresh it with `get_pull_request_section` whenever proofs
   change. Always do this, even when Prova also comments on the pull request: that comment
   only appears on repositories where the Prova GitHub App is installed. Only synthetic
   screenshots and videos are embedded; the rest stays in Prova behind sign-in.

## Review comments

Reviewers comment on proofs in Prova, often pinned to a point on a screenshot or on a stretch
of a video. When asked to
address the comments on a proof ("Use Prova to read the review comments on proof <id>…"):

1. `list_comments` with the proof id returns the open threads. A thread with `image` and
   `pin` points at a spot on that screenshot (`pin.description` says where; open
   `image.url` to look). A thread with `video` is about the stretch of that video from
   `video.from` to `video.to` (`video.markers` names the steps it overlaps); with a `pin`,
   it points at that spot on the frame during the stretch.
2. Make the changes they ask for.
3. `resolve_comment` on every thread you addressed. Reply with `reply_to_comment` only when
   needed: you disagree, cannot do what it asks, or need to ask something. Re-run the scenario and update the proof's evidence
   when the screenshots changed.

## Reviewed proofs

People review proofs in Prova, as on a pull request, and so can another agent connected as a
reviewer; `get_proof` and `list_proofs` show `review` (`verdict`, `reviewer`,
`reviewer_kind`, `note`) and `round` (1, or one more than the proof it supersedes). `approved` needs nothing; `changes_requested` means
the code needs work; `rejected` means the proof does not show the change works (wrong
scenario, missing or unconvincing evidence). A reviewed proof never changes: `update_proof`,
`set_proof_status` and `add_evidence` refuse it. Closing a proof (`closed`) is separate from
review. When asked to address a proof that was sent back ("Proof <id> was sent back in Prova…"
or "…was rejected in Prova…"), including from a Prova comment on a pull request you are
working on (it starts with `<!-- prova:handoff -->` and is posted by Prova's GitHub App):

1. `get_proof` for `review.verdict`, `review.note` and `next_step` (what to do), and
   `list_comments` for the open comments.
2. Make the changes the review asks for.
3. `create_proof` with `supersedes` set to the reviewed proof's id. Without `app` or
   `pull_requests` it keeps the reviewed proof's. Run the scenario again, attach fresh
   evidence and set the status, as for any proof.
4. `resolve_comment` on the reviewed proof's threads you addressed (reply only when you
   disagree or cannot do what it asks), and refresh the pull request's `## Proof` section.

The same comment is posted when a proof is approved ("Prova: proof approved"): then
there is nothing to change for that proof, unless it names open review comments.

Review comments can carry a `severity` (`blocker`, `major`, `minor`) and a `category`
(`flow`, `visual`, `copy`, `accessibility`, `other`): fix blockers first, then major, then
minor. A proof cannot be approved while blocker threads are open (`open_blockers`). When a
reviewer agent reviews your proofs, call `wait_for_review` after `set_proof_status`: it
waits up to 50 seconds and returns the verdict, or `waiting` (call it again).

If your client can subscribe to MCP events and the Prova server offers them, subscribe to
`proof.reviewed` with the proof's `proof_id` instead of waiting in a loop, and to
`comment.created` to answer reviewers. An event only says what happened: read the proof with
`get_proof` and the comments with `list_comments` before you act.

## Regression checks

An approved proof is what later changes must not break. Once its pull request is merged (or,
without a repository, once it is approved), Prova lists it as a regression check of its
application.

1. Before you build, call `list_regression_checks` with the `repository` (or `app`). Read the
   steps and expected results, and treat the scenarios your change could affect as acceptance
   criteria. `view_evidence` shows an approved screenshot.
2. After building, go through each of those again for real, and attach what you saw to the new
   proof with `add_evidence`.
3. Call `record_regression` on the new proof with one result per check: `holds`, `broken` or
   `changed`, the `evidence_ids` that show it, and a `note` saying what is different for the
   last two.
   - `broken`: fix the code, go through it again and record it once more.
   - `changed`: only when the user asked for the new behaviour. The old check is retired once
     your proof is approved and merged.

Record only what you ran. The reviewer sees each result next to the approved screenshots, and
also the checks you left out. Results do not carry over to a proof that supersedes yours, so
record them again there.

## People who review

An application can have reviewers, who are asked on every proof. `waiting_for` on a proof names
who it still waits for ("Bob or Carla": either is enough); `wait_for_review` returns the verdict once they have answered.
When the user wants someone in particular ("ask Ana to review this"):

- pass their name in `reviewers` on `create_proof`, or call `request_review` with the proof id
  for a proof that exists. `me` is the user you act for.
- `list_reviewers` lists who can review the application's proofs. If a name fits nobody, or
  more than one person, ask the user; never pick someone yourself.
- everyone asked by name must approve. Where one of the application's reviewers is enough,
  naming one means the others are not asked. One person requesting changes sends the proof back. A
  proof that supersedes it asks the same people again, so don't repeat `reviewers`.

Ask only people the user named. Only a person can take someone off a proof. The proof stops
changing at the first approval, so finish the evidence before you ask.

## Reviewing proofs (reviewer role)

An MCP client has roles, set in Prova under Settings > MCP clients: a builder publishes
proofs, a reviewer reviews them. Prova lists only the tools of your roles. You never review a
proof your own client created. When you are the reviewer:

1. `list_proofs` with `review: "none"` (and the repository, pull request or app you were
   given) to find proofs waiting, then `get_proof` for the scenario, evidence and `round`.
   On a later round, check the items on the proof it supersedes were really addressed
   (`list_comments` with `include_resolved`).
2. `view_evidence` on each screenshot (and video frames at the step markers) to look at the
   pixels yourself; give `region` to zoom in on text, alignment or focus states.
3. `review_proof` with `verdict` (`approved`, `changes_requested` or `rejected`), a short
   `note`, and one item per problem with `severity`, `category` and the spot (`evidence_id`
   with `x`, `y`) or video stretch (`from_seconds`, `to_seconds`) it is about. Approve only
   when nothing blocks the change. Past round 3, list what is left and let a person decide
   rather than starting another round over minor items.

### Review lanes

An app can have review lanes: its own kinds of review (design, accessibility, legal or
anything the team names), each with criteria and instructions. `list_review_lanes` shows
them; `proof.lanes` shows where a proof stands in each.

- Building: read the lanes' criteria before you prove a change and cover them in the
  evidence (for example a video of keyboard use when an accessibility lane checks it).
- Reviewing: `list_review_queue` (with `lane` when you review in one) lists proofs waiting
  for you. Read the lane's brief with `get_review_lane` and follow it, judge only that
  lane's criteria, and pass `lane` to `review_proof`, with the `criterion` id on each item.
  The proof gets its verdict once every required lane is settled; a required lane that asks
  for changes sends it back at once. A lane with `sign_off: person` waits for a person to
  confirm your verdict.

## Rules

- Only publish what you observed. Never mark a proof `passed` without running it.
- One behaviour per proof; keep titles specific ("Checkout rejects expired cards", not
  "Tests").
- Prefer a preview environment URL when the project has one, so reviewers can try it.
- Use `list_proofs` with the pull request to see what is already proven before adding more.
- Set `commit_sha` to the commit you tested (`git rev-parse HEAD`), so the proof check before
  pull requests and the reviewer can see it matches the code.

## Without the MCP tools

If the `prova` tools are not loaded (for example a cloud session whose working directory
is outside the repository), call the same server over HTTP. Each request stands alone: no
`initialize`, no session. `PROVA_URL` is the deployment (`https://app.prova.observer` for
Prova Cloud) and `PROVA_TOKEN` is the agent token, both from the environment.

```sh
prova_call() {  # prova_call TOOL 'JSON arguments'
  curl -sS "${PROVA_URL:-https://app.prova.observer}/mcp" \
    -H "Authorization: Bearer $PROVA_TOKEN" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H 'MCP-Protocol-Version: 2025-11-25' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"$1\",\"arguments\":$2}}"
}
prova_call list_proofs '{"repository":"owner/name","pull_request_number":123}'
prova_call get_pull_request_section '{"repository":"owner/name","number":123}'
```

Use `"method":"tools/list"` once to read the tools' parameters. For large screenshots,
write the JSON body to a file and pass `-d @body.json`. The `prova` command-line client
(`prova proof create --file proof.json`, `prova upload`) uses the same two variables.

Never ask for the token, print it, or write it to a file. If `PROVA_TOKEN` is not set, tell
the person to set it in their environment and stop.
