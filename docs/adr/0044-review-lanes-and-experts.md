# 0044. Review lanes and review experts

Status: Accepted (2026-12-16)

## Context
ADR 0043 lets a reviewer agent give a proof its verdict. A proof still has one verdict, so a
team cannot ask several kinds of reviewer to pass a change: say design, accessibility, legal
and a person from product. Each of those functions knows things the others do not, and wants
to write down what it checks once and have every proof checked against it, by an agent where
that is good enough and by a person where it is not.

Which functions a team has is the team's business: design, legal and compliance are examples,
not a list. And the knowledge behind a good review (a WCAG checklist, a brand's rules, privacy
law for a market) is worth sharing between teams, so it should travel as a package that
anyone can write, read, fork and improve, and that a team installs instead of rewriting.

## Decision
- **Review lanes, defined by the team.** An application has any number of lanes
  (`review_lanes`, migration 0023). A lane has a name, a description, criteria (id, title,
  description, default severity and category), instructions for its reviewers (the expertise
  and context), whether it is required, who settles it (`sign_off`: `any` = an agent's or a
  person's verdict; `person` = an agent may give a first verdict, a person confirms it), and
  optionally which reviewer clients may review in it (none listed = any reviewer client).
  People who edit the app manage its lanes (Applications > app > Review lanes); agents read
  them (`ListReviewLanes`, MCP `list_review_lanes`) so a reviewer fetches its brief from Prova.
- **One verdict per lane, then one for the proof.** `ReviewProof` takes `lane_id`. A lane
  keeps at most one agent verdict and one person verdict (`proof_lane_reviews`); the person's
  wins, and under `person` sign-off the agent's alone does not settle the lane. Once every
  required lane is settled the proof gets its verdict, written to the proof as before so pull
  request comments, hand-offs, Slack and `wait_for_review` keep working: rejected if a required
  lane rejected, changes requested if one asked for changes, approved when all approved. A
  required lane that sends the proof back settles it at once, so the builder starts on round
  two without waiting for the other lanes. The verdict's note lists each lane's outcome.
- **Rules carry over per lane.** An agent never reviews its own proof, a draft, or a lane it
  already reviewed; nobody approves a lane while that lane's blocker threads are open. A
  person may still give the proof a verdict directly (an override). Agents on an app with
  lanes must name one. Comments take `lane_id` and `criterion`, so the builder sees which lane
  and which criterion each item comes from.
- **Review experts: a portable package.** A directory with `expert.yaml` (apiVersion
  `prova.observer/expert/v1`, name, title, version, description, authors, licence, homepage,
  the evidence it needs, its criteria, a suggested lane setup) and `SKILL.md` (the
  instructions; an Agent Skills file, so the same expert runs in any agent), plus optional
  `references/*.md` that are appended to the instructions. `pkg/experts` loads and checks one;
  the format is described in `docs/review-experts.md` and examples live in `experts/`.
- **Installing an expert makes a lane.** `InstallExpert` takes a GitHub location
  (`github.com/owner/repo[/dir][@ref]`), fetches that one tarball from codeload.github.com
  (no other host, at most 5 MiB, files under the directory only), and creates a lane, or
  updates one, recording where it came from (`source`: location, version, commit or ref, and a
  digest of the files). `PreviewExpert` shows it first. The team can edit the lane afterwards;
  the lane then says it was changed from the package. Upgrading is installing again on the
  same lane: never automatic.
- **Runs anywhere.** `prova review --proof ID --lane NAME` runs a reviewer agent headless with
  the lane's brief (default `claude -p` with Prova's MCP server; `--agent` takes any command,
  `--print-prompt` prints the prompt for anything else); `prova review --watch --lane NAME`
  keeps reviewing new proofs in that lane. `prova expert check DIR` checks a package before it
  is shared. The CLI uses an agent token with the reviewer role (`PROVA_TOKEN`).

## Consequences
- The open engine has everything a team needs to define, share and run reviewers. A catalogue
  to browse and rate experts (agreement with people, overruled verdicts, installs), a hosted
  runner and paid experts are distribution features (ADR 0002) for later; the source and
  digest on lanes are what they build on.
- Installing reads a public GitHub repository from the api server: one fixed host over HTTPS,
  so a team cannot make the server fetch internal addresses. Private packages are pasted in as
  lanes, or installed from a fork.
- Instructions are data for the reviewer agent, written by whoever wrote the package. A
  reviewer client can only review and comment, so a hostile package can at worst produce bad
  verdicts, which people see per lane and can override.
- Apps without lanes behave exactly as before.
