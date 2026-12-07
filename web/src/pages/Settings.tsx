import { useState } from "react";
import { access, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { AddClientDialog } from "../components/AddClient";
import { CopyField, Dialog, Empty, ErrorBox, Loading, SecretField } from "../components/ui";
import { AgentReady } from "../components/AgentSetup";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

function Agents({ me }: { me: GetMeResponse }) {
  const list = useAsync(() => access.listAgents({}), []);
  const [adding, setAdding] = useState(false);
  const [rotated, setRotated] = useState<{ name: string; token: string; prompt: string }>();
  const revoke = async (id: string, name: string) => {
    if (!confirm(`Revoke ${name}? It stops working immediately.`)) return;
    await access.revokeAgent({ id });
    list.reload();
  };
  const rotate = async (id: string, name: string) => {
    if (!confirm(`Create a new token for ${name}? The current token stops working.`)) return;
    const res = await access.rotateAgentToken({ id });
    setRotated({ name, token: res.token, prompt: res.setupPrompt });
  };
  const active = list.data?.agents.filter((a) => !a.revokeTime) ?? [];
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>MCP clients</h2>
          <p className="muted">AI agents that publish proofs. Each one has its own identity and token.</p>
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
          <p className="muted">Add your coding agent, give it its token and paste the prompt into it.</p>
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
                  <td data-label="Connected with">{a.source === "oauth" ? "OAuth sign-in" : "token"}</td>
                  <td data-label="Sponsor">{a.sponsorEmail || "operator"}</td>
                  <td className="muted" data-label="Last used">{ago(date(a.lastSeenTime)) || "never"}</td>
                  <td className="actions">
                    {a.source === "token" && (
                      <button className="link" onClick={() => rotate(a.id, a.name)}>
                        New token
                      </button>
                    )}
                    <button className="link danger" onClick={() => revoke(a.id, a.name)}>
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {adding && <AddClientDialog mcpUrl={me.mcpUrl} onClose={() => setAdding(false)} onCreated={list.reload} />}
      {rotated && (
        <Dialog title={`New token for ${rotated.name}`} onClose={() => setRotated(undefined)} done wide>
          <AgentReady {...rotated} mcpUrl={me.mcpUrl} />
          <div className="dialog-actions">
            <button className="button primary" onClick={() => setRotated(undefined)}>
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
      <p className="muted">For CI systems without OIDC. Prefer a trust policy for GitHub Actions: it needs no secret.</p>
      <form className="inline-form" onSubmit={create}>
        <input placeholder="Name, e.g. Jenkins" value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} />
        <input placeholder="Limit to repositories (optional): acme/web, acme/api" value={repos} onChange={(e) => setRepos(e.target.value)} />
        <button className="button">Create token</button>
      </form>
      {error && <p className="error-text">{error}</p>}
      {token && <SecretField label="New token (shown only once)" value={token} />}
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
                  <td data-label="Repositories">{t.repositories.join(", ") || "all"}</td>
                  <td className="muted" data-label="Expires">{date(t.expireTime)?.toLocaleDateString()}</td>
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
      const res = await access.createTrustPolicy({ policy: { repositories: repos.split(/[\s,]+/).filter(Boolean), refPattern: ref } });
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
      <p className="muted">Let workflows in these repositories publish proofs with their OIDC token. No secret is stored in GitHub.</p>
      <form className="inline-form" onSubmit={create}>
        <input placeholder="Repositories: acme/web, acme/api" value={repos} onChange={(e) => setRepos(e.target.value)} required />
        <input placeholder="Branch or ref (optional), e.g. refs/heads/*" value={ref} onChange={(e) => setRef(e.target.value)} />
        <button className="button">Trust</button>
      </form>
      {error && <p className="error-text">{error}</p>}
      {snippet && <CopyField label="Add to your workflow" value={snippet} multiline />}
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
                  <td className="strong primary">{p.repositories.join(", ")}</td>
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

export function Settings({ me }: { me: GetMeResponse }) {
  if (!me.scopes.includes("admin")) {
    return <Empty title="Settings are for people">Agents and CI tokens cannot manage this team.</Empty>;
  }
  return (
    <>
      <div className="page-head">
        <h1>Settings</h1>
      </div>
      <Agents me={me} />
      <TrustPolicies />
      <ApiTokens />
    </>
  );
}
