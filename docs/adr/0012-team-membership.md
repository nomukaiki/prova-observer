# 0012. Invite-only team membership, admins manage people

Status: Accepted (2026-12-08)

## Context
Until now, everyone the identity provider verified became a member of the team when they
signed in (unless `PROVA_ALLOWED_DOMAINS` was set). With Google sign-in and no domain
limit, any Google account could join a deployment and read every proof. There was also no
way to see who is in the team or to remove someone.

## Decision
1. **Flat teams.** A team (`organizations`) owns its proofs, repositories, MCP clients, API
   tokens and trust policies; every query already filters by `org_id` (ADR 0002). There is
   no organisation above teams. Roles stay `owner` and `member`; the UI calls owners
   *admins*.
2. **Sign-in admits only** (`store.Admit`): existing members; the first person to sign in
   to an empty team (its owner); a person with an open invitation for their verified e-mail
   address (the invitation is accepted in the same transaction); or someone whose verified
   e-mail domain is in `PROVA_ALLOWED_DOMAINS`. Anyone else is refused and nothing is
   stored about them. `PROVA_ALLOWED_DOMAINS` changes meaning: it used to limit sign-in to
   those domains, now it lets those domains in without an invitation; invited people from
   other domains also get in.
3. **Invitations** (`team_invitations`) are bound to one lower-cased address and one team,
   valid 14 days, replaced by a newer one for the same address, and carry the role the
   person gets. No link or e-mail: signing in with that verified address is the proof.
4. **Only admins manage people.** `CreateInvitation`, `RevokeInvitation`, `SetMemberRole`
   and removing someone else need the owner role (or the operator). Members can list the
   team's people and leave. Agents, API tokens and CI never have the `admin` scope, so they
   cannot call any of these. The last owner cannot be removed or demoted.
5. **Removal is immediate**: the membership, the person's sessions in the team, the MCP
   clients they sponsor (and their OAuth tokens), the API tokens they created and the
   invitations they sent are deleted or revoked in one transaction. Proofs they published
   stay with the team.
6. **Distributions** that sign people in elsewhere (`api.Options.AccountURL` set, ADR 0010)
   keep their own invitations: `CreateInvitation` refuses and the UI links to the account
   service. Listing, removing and promoting people work the same.

## Consequences
- Upgrading a deployment that relied on open sign-in: people who are already members keep
  their access; new people need an invitation or an allowed domain.
- Members can still create MCP clients, API tokens and trust policies for the team; those
  are revoked when they leave (trust policies belong to the team and stay).
