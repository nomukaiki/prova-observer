import { useState } from "react";
import { access, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { AddClientDialog } from "../components/AddClient";
import {
  CopyField,
  Dialog,
  Empty,
  ErrorBox,
  Loading,
  SecretField,
} from "../components/ui";
import { AgentReady } from "../components/AgentSetup";
import { SlackSettings } from "../components/Slack";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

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
            AI agents that publish proofs. Each one has its own identity and
            token.
          </p>
        </div>
        <button className="button primary" onClick={() => setAdding(true)}>
          Add MCP client
        </button>
      </div>
      {list.error ? (
        <ErrorBox error={list.error} />
      ) : !list.data ? (
        <Loading />
      ) : active.length === 0 ? (
        <Empty title="No MCP clients yet">
          <p className="muted">
            Add your coding agent, give it its token and paste the prompt into
            it.
          </p>
        </Empty>
      ) : (
        <div className="card flush">
          <table className="table stack">
            <thead>
              <tr>
                <th>Name</th>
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
                  <td data-label="Connected with">
                    {a.source === "oauth" ? "OAuth sign-in" : "token"}
                  </td>
                  <td data-label="Sponsor">{a.sponsorEmail || "operator"}</td>
                  <td className="muted" data-label="Last used">
                    {ago(date(a.lastSeenTime)) || "never"}
                  </td>
                  <td className="actions">
                    {a.source === "token" && (
                      <button
                        className="link"
                        onClick={() => rotate(a.id, a.name)}
                      >
                        New token
                      </button>
                    )}
                    <button
                      className="link danger"
                      onClick={() => revoke(a.id, a.name)}
                    >
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {adding && (
        <AddClientDialog
          mcpUrl={me.mcpUrl}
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

function ApiTokens() {
  const list = useAsync(() => access.listApiTokens({}), []);
  const [name, setName] = useState("");
  const [repos, setRepos] = useState("");
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    try {
      const repositories = repos.split(/[\s,]+/).filter(Boolean);
      const res = await access.createApiToken({ name, repositories });
      setToken(res.token);
      setName("");
      setRepos("");
      list.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <section>
      <h2>API tokens</h2>
      <p className="muted">
        For CI systems without OIDC. Prefer a trust policy for GitHub Actions:
        it needs no secret.
      </p>
      <form className="inline-form" onSubmit={create}>
        <input
          placeholder="Name, e.g. Jenkins"
          value={name}
          onChange={(e) => setName(e.target.value)}
          required
          maxLength={100}
        />
        <input
          placeholder="Limit to repositories (optional): acme/web, acme/api"
          value={repos}
          onChange={(e) => setRepos(e.target.value)}
        />
        <button className="button">Create token</button>
      </form>
      {error && <p className="error-text">{error}</p>}
      {token && (
        <SecretField label="New token (shown only once)" value={token} />
      )}
      {list.data && list.data.apiTokens.length > 0 && (
        <div className="card flush">
          <table className="table stack">
            <thead>
              <tr>
                <th>Name</th>
                <th>Token</th>
                <th>Repositories</th>
                <th>Expires</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list.data.apiTokens.map((t) => (
                <tr key={t.id}>
                  <td className="strong primary">{t.name}</td>
                  <td>
                    <code>{t.prefix}…</code>
                  </td>
                  <td data-label="Repositories">
                    {t.repositories.join(", ") || "all"}
                  </td>
                  <td className="muted" data-label="Expires">
                    {date(t.expireTime)?.toLocaleDateString()}
                  </td>
                  <td className="actions">
                    <button
                      className="link danger"
                      onClick={async () => {
                        if (confirm(`Revoke ${t.name}?`)) {
                          await access.revokeApiToken({ id: t.id });
                          list.reload();
                        }
                      }}
                    >
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function TrustPolicies() {
  const list = useAsync(() => access.listTrustPolicies({}), []);
  const [repos, setRepos] = useState("");
  const [ref, setRef] = useState("");
  const [snippet, setSnippet] = useState("");
  const [error, setError] = useState("");
  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    try {
      const res = await access.createTrustPolicy({
        policy: {
          repositories: repos.split(/[\s,]+/).filter(Boolean),
          refPattern: ref,
        },
      });
      setSnippet(res.workflowSnippet);
      setRepos("");
      setRef("");
      list.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  return (
    <section>
      <h2>GitHub Actions</h2>
      <p className="muted">
        Let workflows in these repositories publish proofs with their OIDC
        token. No secret is stored in GitHub.
      </p>
      <form className="inline-form" onSubmit={create}>
        <input
          placeholder="Repositories: acme/web, acme/api"
          value={repos}
          onChange={(e) => setRepos(e.target.value)}
          required
        />
        <input
          placeholder="Branch or ref (optional), e.g. refs/heads/*"
          value={ref}
          onChange={(e) => setRef(e.target.value)}
        />
        <button className="button">Trust</button>
      </form>
      {error && <p className="error-text">{error}</p>}
      {snippet && (
        <CopyField label="Add to your workflow" value={snippet} multiline />
      )}
      {list.data && list.data.policies.length > 0 && (
        <div className="card flush">
          <table className="table stack">
            <thead>
              <tr>
                <th>Repositories</th>
                <th>Ref</th>
                <th>Audience</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {list.data.policies.map((p) => (
                <tr key={p.id}>
                  <td className="strong primary">
                    {p.repositories.join(", ")}
                  </td>
                  <td data-label="Ref">{p.refPattern || "any"}</td>
                  <td>
                    <code>{p.audience}</code>
                  </td>
                  <td className="actions">
                    <button
                      className="link danger"
                      onClick={async () => {
                        if (confirm("Delete this trust policy?")) {
                          await access.deleteTrustPolicy({ id: p.id });
                          list.reload();
                        }
                      }}
                    >
                      Delete
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function Team({ me, onSaved }: { me: GetMeResponse; onSaved: () => void }) {
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const addr = me.teamAddress;
  const [name, setName] = useState(me.teamName);
  const [label, setLabel] = useState(addr?.label ?? "");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const newLabel = label.trim().toLowerCase();
  const moving = !!addr && newLabel !== "" && newLabel !== addr.label;
  const changed = name.trim() !== me.teamName || moving;
  const shown = (l: string) => `${addr?.prefix ?? ""}${l}${addr?.suffix ?? ""}`;
  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setNotice("");
    if (
      moving &&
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
          `${res.publicUrl}/auth/login?return=${encodeURIComponent("/settings?moved=1")}`,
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
          The team now lives at <strong>{shown(addr.label)}</strong>. Update the
          MCP URL in your agents to {shown(addr.label)}/mcp.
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
            {moving && (
              <small className="muted">
                People and agents move to {shown(newLabel)}.
                {addr.forwardDays > 0 &&
                  ` The old address forwards to it for ${addr.forwardDays} days, and nobody else can take it in that time.`}
              </small>
            )}
          </label>
        )}
        {error && <p className="error-text">{error}</p>}
        {notice && <p className="muted">{notice}</p>}
        {isAdmin && (
          <button className="button primary" disabled={!changed || saving}>
            {saving ? "Saving…" : moving ? "Save and move" : "Save"}
          </button>
        )}
      </form>
    </section>
  );
}

function Members({ me }: { me: GetMeResponse }) {
  const list = useAsync(() => access.listMembers({}), []);
  const [email, setEmail] = useState("");
  const [admin, setAdmin] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const hosted = !!me.accountUrl;
  // A distribution that signs people in itself either takes invitations here
  // (teamInvitations) or on its account site.
  const inviteHere = isAdmin && (!hosted || me.teamInvitations);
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
        role: admin ? "owner" : "member",
      });
      setEmail("");
      setAdmin(false);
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
      : `Remove ${label} from the team? They are signed out now, and the MCP clients and API tokens they created stop working.`;
    if (confirm(q))
      run(
        () => access.removeMember({ userId: id }),
        self ? () => window.location.assign("/") : undefined,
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
            Everyone here can see and publish this team's proofs.{" "}
            {isAdmin ? "As an admin you" : "Team admins"} invite, remove and
            promote people.
          </p>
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
          <label className="check">
            <input
              type="checkbox"
              checked={admin}
              onChange={(e) => setAdmin(e.target.checked)}
            />{" "}
            Admin
          </label>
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
                        {m.role === "owner" ? "Admin" : "Member"}
                      </td>
                      <td className="muted" data-label="Last sign-in">
                        {ago(date(m.lastSignInTime)) || "never"}
                      </td>
                      <td className="actions">
                        {isAdmin && !lastOwner && (
                          <button
                            className="link"
                            onClick={() =>
                              run(() =>
                                access.setMemberRole({
                                  userId: m.userId,
                                  role: m.role === "owner" ? "member" : "owner",
                                }),
                              )
                            }
                          >
                            {m.role === "owner" ? "Make member" : "Make admin"}
                          </button>
                        )}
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
                      {i.role === "owner" ? "Admin" : "Member"} (invited)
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
}: {
  me: GetMeResponse;
  reloadMe: () => void;
}) {
  if (!me.scopes.includes("admin")) {
    return (
      <Empty title="Settings are for people">
        Agents and CI tokens cannot manage this team.
      </Empty>
    );
  }
  return (
    <>
      <div className="page-head">
        <h1>Settings</h1>
      </div>
      <Team me={me} onSaved={reloadMe} />
      <Members me={me} />
      <SlackSettings back="/settings" />
      <Agents me={me} />
      <TrustPolicies />
      <ApiTokens />
    </>
  );
}
