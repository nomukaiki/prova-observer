-- Applications without a repository (ADR 0055): work built in a conversation or a design tool,
-- with no commits and no pull requests. In such an app a proof without a pull request is
-- finished by its review: approved, it is archived; replaced by a newer proof, it is archived.
-- The setting stays when the app gains a repository, so finished proofs stay archived.
ALTER TABLE apps ADD COLUMN without_repository boolean NOT NULL DEFAULT false;

-- What the proof tested when there is no commit to name: "v3", "Homepage, second draft".
ALTER TABLE proofs ADD COLUMN version text NOT NULL DEFAULT '';
