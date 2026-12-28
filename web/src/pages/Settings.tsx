import { SanchoSettings } from "../components/Sancho";
import { useState } from "react";
import { access, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { usePage } from "../analytics";
import { ago } from "../format";
import { AddClientDialog, ConnectClient } from "../components/AddClient";
import { AgentEvents } from "../components/AgentEvents";
import { ClaudeAutoConnect } from "../components/ClaudeAutoConnect";
import {
  CopyField,
  Dialog,
  Empty,
  ErrorBox,
  Loading,
  Link,
} from "../components/ui";
import { useLocation } from "../router";
import { can, roleChoices, roleValue, teamRoleLabel, teamRoles } from "../roles";
import { SideLayout } from "./Proofs";
import { AgentReady } from "../components/AgentSetup";
import { SlackSettings } from "../components/Slack";
import { GitHubAppSettings } from "../components/GitHubApp";
import type { Agent, GetMeResponse } from "../gen/prova/v1/access_pb";

function AgentRoles({ agent, onChange }: { agent: Agent; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const value = roleValue(agent.roles);
  const label = roleChoices.find((c) => c.value === value)!.label;
  if (!agent.canEdit) return <span>{label}</span>;
  const change = async (next: string) => {
    const choice = roleChoices.find((c) => c.value === next)!;
    if (
      choice.roles.includes("reviewer") &&
      !agent.roles.includes("reviewer") &&
      !confirm(
        `Let ${agent.name} review proofs? Its approvals count like a person's: they post "proof approved" on the pull request and can let your PR workflow mark it ready or merge it. It never reviews a proof it created.`,
      )
    )
      return;
    setBusy(true);
    setError("");
    try {
      await access.setAgentRoles({ id: agent.id, roles: choice.roles });
      onChange();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <select
        className="role-select"
        aria-label={`Role of ${agent.name}`}
        value={value}
        disabled={busy}
        onChange={(e) => change(e.target.value)}
      >
        {roleChoices.map((c) => (
          <option key={c.value} value={c.value}>
            {c.label}
          </option>
        ))}
      </select>
      {error && <p className="error-text small">{error}</p>}
    </>
  );
}

function Agents({ me }: { me: GetMeResponse }) {
  const list = useAsync(() => access.listAgents({}), [], ["agents"]);
  // The app setup card links here with ?add=mcp to open the dialog straight away.
  const [adding, setAdding] = useState(
    () => new URLSearchParams(window.location.search).get("add") === "mcp",
  );
  const close = () => {
    setAdding(false);
    if (window.location.search)
      window.history.replaceState(null, "", window.location.pathname);
  };
  const [rotated, setRotated] = useState<{
    name: string;
    token: string;
    prompt: string;
  }>();
  const revoke = async (id: string, name: string) => {
    if (!confirm(`Revoke ${name}? It stops working immediately.`)) return;
    await access.revokeAgent({ id });
    list.reload();
  };
  const rotate = async (id: string, name: string) => {
    if (
      !confirm(
        `Create a new token for ${name}? The current token stops working.`,
      )
    )
      return;
    const res = await access.rotateAgentToken({ id });
    setRotated({ name, token: res.token, prompt: res.setupPrompt });
  };
  const active = list.data?.agents.filter((a) => !a.revokeTime) ?? [];
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>MCP clients</h2>
          <p className="muted">
            AI agents that publish and review proofs. Each one has its own
            identity and a role: builders publish proofs, reviewers review
            other clients' proofs.
          </p>
          {!can(me, "publish") && (
            <p className="muted">
              A client never does more than the person who adds it. You are a{" "}
              {teamRoleLabel(me.role).toLowerCase()}, so yours can{" "}
              {can(me, "review") ? "read, comment and review" : "read and comment"}, but not
              publish.
            </p>
          )}
        </div>
        {active.length > 0 && (
          <button className="button primary" onClick={() => setAdding(true)}>
            Add MCP client
          </button>
        )}
      </div>
      {list.error ? (
        <ErrorBox error={list.error} />
      ) : !list.data ? (
        <Loading />
      ) : active.length === 0 ? (
        // Nothing connected yet: show the ways to add one right here, as if Add MCP
        // client had been pressed.
        <div className="card flush">
          <ConnectClient mcpUrl={me.mcpUrl} permissions={me.permissions} onChange={list.reload} />
        </div>
      ) : (
        <div className="card flush">
          <table className="table stack">
            <thead>
              <tr>
                <th>Name</th>
                <th>Role</th>
                <th>Connected with</th>
                <th>Sponsor</th>
                <th>Last used</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {active.map((a) => (
                <tr key={a.id}>
                  <td className="strong primary">{a.name}</td>
                  <td data-label="Role">
                    <AgentRoles agent={a} onChange={list.reload} />
                  </td>
                  <td data-label="Connected with">
                    {a.source === "oauth" ? "OAuth sign-in" : "token"}
                  </td>
                  <td data-label="Sponsor">{a.sponsorEmail || "operator"}</td>
                  <td className="muted" data-label="Last used">
                    {ago(date(a.lastSeenTime)) || "never"}
                    {a.paused && (
                      <div className="small">
                        Paused until its sponsor signs in again
                      </div>
                    )}
                  </td>
                  <td className="actions">
                    {a.canEdit && a.source === "token" && (
                      <button
                        className="link"
                        onClick={() => rotate(a.id, a.name)}
                      >
                        New token
                      </button>
                    )}
                    {a.canEdit && (
                      <button
                        className="link danger"
                        onClick={() => revoke(a.id, a.name)}
                      >
                        Revoke
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <ClaudeAutoConnect me={me} />
      <AgentEvents me={me} />
      {adding && active.length > 0 && (
        <AddClientDialog
          mcpUrl={me.mcpUrl}
          permissions={me.permissions}
          onClose={close}
          onCreated={list.reload}
        />
      )}
      {rotated && (
        <Dialog
          title={`New token for ${rotated.name}`}
          onClose={() => setRotated(undefined)}
          done
          wide
        >
          <AgentReady {...rotated} mcpUrl={me.mcpUrl} />
          <div className="dialog-actions">
            <button
              className="button primary"
              onClick={() => setRotated(undefined)}
            >
              Done
            </button>
          </div>
        </Dialog>
      )}
    </section>
  );
}

/** Settings > Team on a distribution that manages teams elsewhere (ADR 0036): the team's
 * details, read-only, and for admins a link to where they rename, move or delete it. */
function TeamDetails({ me }: { me: GetMeResponse }) {
  const isAdmin = me.kind === "user" && me.role === "owner";
  const addr = me.teamAddress;
  const url = addr ? `${addr.prefix}${addr.label}${addr.suffix}` : "";
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Team</h2>
          <p className="muted">
            {isAdmin
              ? "You rename the team, change its logo, move it or delete it in your teams' admin area."
              : "Team admins rename the team, change its logo, move it or delete it."}
          </p>
        </div>
      </div>
      <div className="card">
        <dl className="team-details">
          {me.teamIconUrl && (
            <>
              <dt>Logo</dt>
              <dd>
                <img
                  className="team-logo"
                  src={me.teamIconUrl}
                  alt={`${me.teamName} logo`}
                  width={64}
                  height={64}
                />
              </dd>
            </>
          )}
          <dt>Name</dt>
          <dd>{me.teamName}</dd>
          {addr && (
            <>
              <dt>Address</dt>
              <dd>
                <a href={url}>{url}</a>
              </dd>
            </>
          )}
          <dt>Your role</dt>
          <dd>{teamRoleLabel(me.role)}</dd>
        </dl>
        {isAdmin && (
          <a className="button" href={me.teamSettingsUrl}>
            Manage team
          </a>
        )}
      </div>
    </section>
  );
}

function Team({ me, onSaved }: { me: GetMeResponse; onSaved: () => void }) {
  if (me.teamSettingsUrl) return <TeamDetails me={me} />;
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const addr = me.teamAddress;
  const [name, setName] = useState(me.teamName);
  const [label, setLabel] = useState(addr?.label ?? "");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [typed, setTyped] = useState("");
  const newLabel = label.trim().toLowerCase();
  const moving = !!addr && newLabel !== "" && newLabel !== addr.label;
  // Without forwarding a move breaks every link and MCP client at once (ADR 0032), so the
  // admin types the new address to confirm.
  const breaking = moving && addr!.forwardDays === 0;
  const confirmed = !breaking || typed.trim().toLowerCase() === newLabel;
  const changed = (name.trim() !== me.teamName || moving) && confirmed;
  const shown = (l: string) => `${addr?.prefix ?? ""}${l}${addr?.suffix ?? ""}`;
  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setNotice("");
    if (
      moving &&
      !breaking &&
      !confirm(
        `Move this team to ${shown(newLabel)}? Everyone signs in there from now on, and MCP clients should be pointed at ${shown(newLabel)}/mcp.` +
          (addr!.forwardDays > 0
            ? ` ${shown(addr!.label)} keeps forwarding people and serving connected agents for ${addr!.forwardDays} days.`
            : ""),
      )
    )
      return;
    setSaving(true);
    try {
      const res = await access.updateTeam({
        name: name.trim(),
        address: moving ? newLabel : "",
      });
      if (moving) {
        // The session belongs to the old address: sign in on the new one, which a
        // distribution does without asking (its account session is still there).
        window.location.assign(
          `${res.publicUrl}/auth/login?return=${encodeURIComponent("/settings/team?moved=1")}`,
        );
        return;
      }
      setNotice("Saved.");
      onSaved();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  };
  const moved =
    new URLSearchParams(window.location.search).get("moved") === "1";
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>Team</h2>
          <p className="muted">
            {isAdmin
              ? "As an admin you can rename the team"
              : "Team admins can rename the team"}
            {addr ? " and change its address." : "."}
          </p>
        </div>
      </div>
      {moved && addr && (
        <p className="notice">
          The team now lives at <strong>{shown(addr.label)}</strong>. Reconnect
          your MCP clients to {shown(addr.label)}/mcp.
        </p>
      )}
      <form className="card" onSubmit={save}>
        <label className="field">
          <span>Name</span>
          <input
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              setError("");
            }}
            disabled={!isAdmin}
            required
            maxLength={100}
          />
        </label>
        {addr && (
          <label className="field">
            <span>Address</span>
            <div className="address-input">
              <span className="muted">{addr.prefix}</span>
              <input
                value={label}
                onChange={(e) => {
                  setLabel(e.target.value);
                  setError("");
                }}
                disabled={!isAdmin}
                required
                minLength={3}
                maxLength={32}
                pattern="[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?"
                title="3 to 32 letters, digits or hyphens, starting and ending with a letter or digit"
                spellCheck={false}
                autoCapitalize="off"
              />
              <span className="muted">{addr.suffix}</span>
            </div>
            {moving && !breaking && (
              <small className="muted">
                People and agents move to {shown(newLabel)}. The old address
                forwards to it for {addr.forwardDays} days, and nobody else can
                take it in that time.
              </small>
            )}
          </label>
        )}
        {breaking && (
          <div className="danger-zone">
            <strong>
              {shown(addr!.label)} stops working as soon as you save.
            </strong>
            <ul>
              <li>
                Links to it in pull requests, Slack and bookmarks stop working.
                Nothing forwards to the new address.
              </li>
              <li>
                Connected MCP clients stop working. Reconnect them to{" "}
                {shown(newLabel)}/mcp.
              </li>
              <li>Everyone in the team signs in again at {shown(newLabel)}.</li>
            </ul>
            <label className="field">
              <span>Type {newLabel} to confirm</span>
              <input
                className="confirm-input"
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                autoCapitalize="off"
                spellCheck={false}
              />
            </label>
          </div>
        )}
        {error && <p className="error-text">{error}</p>}
        {notice && <p className="muted">{notice}</p>}
        {isAdmin && (
          <button
            className={`button ${breaking ? "danger" : "primary"}`}
            disabled={!changed || saving}
          >
            {saving ? "Saving…" : moving ? "Move team" : "Save"}
          </button>
        )}
      </form>
    </section>
  );
}

function Members({ me }: { me: GetMeResponse }) {
  const list = useAsync(() => access.listMembers({}), []);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("member");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const hosted = !!me.accountUrl;
  // A distribution that signs people in itself either takes invitations here
  // (teamInvitations) or on its account site.
  // Roles come from the identity provider: nobody is invited or promoted here (ADR 0050).
  const fromProvider = !!list.data?.providerRoles;
  const inviteHere =
    isAdmin && !!list.data && !fromProvider && (!hosted || me.teamInvitations);
  const [link, setLink] = useState<{ email: string; url: string } | null>(null);
  const run = async (f: () => Promise<unknown>, done?: () => void) => {
    setError("");
    setNotice("");
    try {
      await f();
      done?.();
      list.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  const invite = (e: React.FormEvent) => {
    e.preventDefault();
    const to = email.trim();
    setLink(null);
    run(async () => {
      const res = await access.createInvitation({
        email: to,
        role,
      });
      setEmail("");
      setRole("member");
      if (res.link) setLink({ email: to, url: res.link });
      else
        setNotice(
          `Invited ${to}. They join when they sign in to ${me.publicUrl} with that Google account.`,
        );
    });
  };
  const remove = (id: string, label: string, self: boolean) => {
    const q = self
      ? "Leave this team? You lose access to its proofs straight away."
      : `Remove ${label} from the team? They are signed out now, and the MCP clients and API tokens they created stop working.${fromProvider ? " They can sign in again while your identity provider gives them a role: remove it there too." : ""}`;
    if (confirm(q))
      run(
        () => access.removeMember({ userId: id }),
        self ? () => window.location.assign("/") : undefined,
      );
  };
  // Lowering your own role takes the page's controls away, so it asks first and reloads.
  const setMember = (id: string, to: string, self: boolean) => {
    if (
      self &&
      !confirm(
        `Change your own role to ${teamRoleLabel(to)}? Only another admin can change it back.`,
      )
    )
      return;
    run(
      () => access.setMemberRole({ userId: id, role: to }),
      self ? () => window.location.reload() : undefined,
    );
  };
  const owners =
    list.data?.members.filter((m) => m.role === "owner").length ?? 0;
  return (
    <section id="people">
      <div className="section-head">
        <div>
          <h2>People</h2>
          <p className="muted">
            Everyone here can see this team's proofs; their role says what else
            they can do.{" "}
            {fromProvider
              ? "Roles come from your identity provider and are updated each time a person signs in."
              : `${isAdmin ? "As an admin you" : "Team admins"} invite and remove people and change their role.`}
          </p>
          <details className="role-help">
            <summary>What each role can do</summary>
            <dl>
              {teamRoles.map((r) => (
                <div key={r.value}>
                  <dt>{r.label}</dt>
                  <dd>{r.hint}</dd>
                </div>
              ))}
            </dl>
          </details>
        </div>
        {hosted && isAdmin && !me.teamInvitations && (
          <a className="button primary" href={`${me.accountUrl}/invite`}>
            Invite people
          </a>
        )}
      </div>
      {isAdmin && me.joinLinks && <JoinLinkCard />}
      {inviteHere && <h3 className="sub">Add users</h3>}
      {inviteHere && (
        <form className="inline-form" onSubmit={invite}>
          <input
            type="email"
            placeholder="E-mail address to invite"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            required
            maxLength={320}
          />
          <select
            aria-label="Role"
            value={role}
            onChange={(e) => setRole(e.target.value)}
          >
            {teamRoles.map((r) => (
              <option key={r.value} value={r.value} title={r.hint}>
                {r.label}
              </option>
            ))}
          </select>
          <button className="button">Invite</button>
        </form>
      )}
      {error && <p className="error-text">{error}</p>}
      {notice && <p className="muted">{notice}</p>}
      {link && (
        <div className="callout">
          <CopyField label={`Join link for ${link.email}`} value={link.url} />
          <p className="muted small">
            Send it to them yourself. It is shown only once and works only for
            someone who signs in with that address.
          </p>
        </div>
      )}
      {list.error ? (
        <ErrorBox error={list.error} />
      ) : !list.data ? (
        <Loading />
      ) : (
        <>
          <h3 className="sub">Users</h3>
          <div className="card flush">
            <table className="table stack">
              <thead>
                <tr>
                  <th>Person</th>
                  <th>Role</th>
                  <th>Last sign-in</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {list.data.members.map((m) => {
                  const self = me.kind === "user" && m.userId === me.id;
                  const lastOwner = m.role === "owner" && owners <= 1;
                  return (
                    <tr key={m.userId}>
                      <td className="primary">
                        <span className="strong">
                          {m.displayName || m.email}
                        </span>
                        {m.displayName && (
                          <div className="muted small">{m.email}</div>
                        )}
                      </td>
                      <td data-label="Role">
                        {isAdmin && !lastOwner && !fromProvider ? (
                          <select
                            className="role-select"
                            aria-label={`Role of ${m.displayName || m.email}`}
                            value={m.role}
                            onChange={(e) =>
                              setMember(m.userId, e.target.value, self)
                            }
                          >
                            {teamRoles.map((r) => (
                              <option
                                key={r.value}
                                value={r.value}
                                title={r.hint}
                              >
                                {r.label}
                              </option>
                            ))}
                          </select>
                        ) : (
                          teamRoleLabel(m.role)
                        )}
                        {fromProvider && !m.rolesConfirmTime && !m.paused && (
                          <div className="muted small">
                            Given in Prova, checked at next sign-in
                          </div>
                        )}
                      </td>
                      <td className="muted" data-label="Last sign-in">
                        {ago(date(m.lastSignInTime)) || "never"}
                        {m.paused && (
                          <div className="small">Paused until they sign in again</div>
                        )}
                      </td>
                      <td className="actions">
                        {(isAdmin || self) && !lastOwner && (
                          <button
                            className="link danger"
                            onClick={() => remove(m.userId, m.email, self)}
                          >
                            {self ? "Leave" : "Remove"}
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
                {list.data.invitations.map((i) => (
                  <tr key={i.id}>
                    <td className="primary">
                      <span className="strong">{i.email}</span>
                      <div className="muted small">
                        Invited by {i.invitedBy || "the operator"}
                      </div>
                    </td>
                    <td data-label="Role">
                      {teamRoleLabel(i.role)}{" "}
                      {fromProvider ? "(invitation not used)" : "(invited)"}
                    </td>
                    <td className="muted">
                      expires {date(i.expireTime)?.toLocaleDateString()}
                    </td>
                    <td className="actions">
                      {isAdmin && (
                        <button
                          className="link danger"
                          onClick={() =>
                            confirm(
                              `Withdraw the invitation for ${i.email}?`,
                            ) &&
                            run(() => access.revokeInvitation({ id: i.id }))
                          }
                        >
                          Withdraw
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </section>
  );
}

// page is the fixed name for Lupa (analytics.ts): it stays when the label changes.
const sections = [
  { key: "team", label: "Team", page: "Settings: Team" },
  { key: "people", label: "People", page: "Settings: People" },
  { key: "mcp", label: "MCP clients", page: "Settings: MCP clients" },
  { key: "github", label: "GitHub", page: "Settings: GitHub" },
  { key: "slack", label: "Slack", page: "Settings: Slack" },
  { key: "sancho", label: "Sancho", page: "Settings: Sancho" },
] as const;

/** Which section a plain /settings link opens: links from elsewhere (the Slack callback,
 * Add MCP client, the distribution's Add users at /settings#people) still point at
 * /settings with a query or a hash. */
function defaultSection(query: URLSearchParams): string {
  if (query.get("slack")) return "slack";
  if (query.get("add") === "mcp") return "mcp";
  const hash = window.location.hash.slice(1);
  if (sections.some((s) => s.key === hash)) return hash;
  return "team";
}

function parseDomains(s: string): string[] {
  return s
    .split(/[\s,;]+/)
    .map((d) => d.trim().toLowerCase().replace(/^@/, ""))
    .filter(Boolean);
}

function JoinLinkCard() {
  const st = useAsync(() => access.getJoinLink({}), []);
  const [error, setError] = useState("");
  const [domains, setDomains] = useState<string | null>(null);
  const set = async (enabled: boolean, keepAddress = false) => {
    setError("");
    try {
      await access.setJoinLink({
        enabled,
        keepAddress,
        domains: enabled && domains !== null ? parseDomains(domains) : [],
      });
      setDomains(null);
      st.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  if (st.error) return <ErrorBox error={st.error} />;
  if (!st.data) return null;
  const l = st.data.joinLink;
  const current = l ? l.domains.join(", ") : st.data.domain;
  const field = (
    <label className="field">
      <span>Allowed e-mail domains</span>
      <input
        type="text"
        value={domains ?? current}
        onChange={(e) => setDomains(e.target.value)}
        placeholder="acme.com, acme.co.uk"
      />
      <span className="muted small">
        Separate domains with commas. Public mail providers such as gmail.com
        can't be added.
      </span>
    </label>
  );
  return (
    <div className="join-link">
      <h3 className="sub">Join link</h3>
      {l ? (
        <>
          <p className="muted">
            Anyone who opens this link and signs in with an address at one of
            the allowed domains joins the team as a member.
          </p>
          <CopyField label="Join link" value={l.url} />
          {field}
          <div className="actions-row">
            {domains !== null && domains !== current && (
              <button
                className="button primary"
                onClick={() => set(true, true)}
              >
                Save domains
              </button>
            )}
            <button
              className="button"
              onClick={() =>
                confirm(
                  "Make a new join link? The current one stops working.",
                ) && set(true)
              }
            >
              New link
            </button>
            <button
              className="link danger"
              onClick={() =>
                confirm("Turn the join link off? It stops working.") &&
                set(false)
              }
            >
              Turn off
            </button>
          </div>
        </>
      ) : st.data.unavailableReason ? (
        <p className="muted">{st.data.unavailableReason}</p>
      ) : (
        <>
          <p className="muted">
            One link to share with your colleagues: anyone who signs in through
            it with an address at one of the allowed domains joins the team as a
            member.
          </p>
          {field}
          <div className="actions-row">
            <button className="button" onClick={() => set(true)}>
              Create a join link
            </button>
          </div>
        </>
      )}
      {error && <p className="error-text">{error}</p>}
    </div>
  );
}

export function Settings({
  me,
  reloadMe,
  section,
}: {
  me: GetMeResponse;
  reloadMe: () => void;
  section: string;
}) {
  const { query } = useLocation();
  // One section at a time, picked in a menu on the left, so the page stays short as
  // settings grow.
  const current =
    sections.find((s) => s.key === section)?.key ?? defaultSection(query);
  usePage(sections.find((s) => s.key === current)?.page);
  if (!me.scopes.includes("admin")) {
    return (
      <Empty title="Settings are for people">
        Agents and CI tokens cannot manage this team.
      </Empty>
    );
  }
  let main;
  if (current === "people") main = <Members me={me} />;
  else if (current === "slack") main = <SlackSettings back="/settings" />;
  else if (current === "mcp") main = <Agents me={me} />;
  else if (current === "github") main = <GitHubAppSettings me={me} />;
  else if (current === "sancho") main = <SanchoSettings me={me} />;
  else main = <Team me={me} onSaved={reloadMe} />;
  return (
    <>
      <div className="page-head">
        <h1>Settings</h1>
      </div>
      <SideLayout
        side={
          <nav className="side-group" aria-label="Settings">
            {sections.map((s) => (
              <Link
                key={s.key}
                to={`/settings/${s.key}`}
                className={`side-link ${current === s.key ? "on" : ""}`}
              >
                {s.label}
              </Link>
            ))}
          </nav>
        }
      >
        {main}
      </SideLayout>
    </>
  );
}
