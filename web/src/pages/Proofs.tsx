import { useState } from "react";
import { ProofStatus, Sensitivity, type Proof } from "../gen/prova/v1/proof_pb";
import { access, proofs, repos } from "../api";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import { useAsync } from "../useAsync";
import { navigate, useLocation } from "../router";
import { Empty, ErrorBox, Loading } from "../components/ui";
import { ProofTable } from "../components/ProofTable";
import { Welcome } from "../components/Welcome";

export function Proofs({ me }: { me: GetMeResponse }) {
  const { query } = useLocation();
  const repo = query.get("repo") ?? "";
  const status = Number(query.get("status") ?? 0) as ProofStatus;
  const sensitivity = Number(query.get("data") ?? 0) as Sensitivity;
  const app = query.get("app") ?? "";
  const [more, setMore] = useState<{ items: Proof[]; token: string }>({ items: [], token: "" });

  const repoList = useAsync(() => repos.listRepositories({}), []);
  const appList = useAsync(() => proofs.listApps({ repository: repo }), [repo]);
  const list = useAsync(async () => {
    setMore({ items: [], token: "" });
    return proofs.listProofs({ repository: repo, app, status, sensitivity, pageSize: 50 });
  }, [repo, app, status, sensitivity]);

  const setFilter = (k: string, v: string) => {
    const q = new URLSearchParams(query);
    if (v && v !== "0") q.set(k, v);
    else q.delete(k);
    navigate(`/${q.size ? "?" + q : ""}`);
  };
  const loadMore = async () => {
    const token = more.token || list.data?.nextPageToken || "";
    const res = await proofs.listProofs({ repository: repo, app, status, sensitivity, pageSize: 50, pageToken: token });
    setMore((m) => ({ items: [...m.items, ...res.proofs], token: res.nextPageToken || "end" }));
  };
  // People who can add agents and have neither agents nor proofs see the welcome instead.
  const canSetUp = (me.kind === "user" || me.kind === "operator") && me.scopes.includes("admin");
  const agents = useAsync(async () => (canSetUp ? access.listAgents({}) : undefined), [canSetUp]);
  const items = [...(list.data?.proofs ?? []), ...more.items];
  const filtered = !!(repo || app || status || sensitivity);
  const activeAgents = agents.data?.agents.filter((a) => !a.revokeTime) ?? [];
  const firstRun = canSetUp && !filtered && list.data?.proofs.length === 0 && agents.data && activeAgents.length === 0;

  if (firstRun) return <Welcome mcpUrl={me.mcpUrl} onDone={agents.reload} />;
  const hasMore = more.token ? more.token !== "end" : !!list.data?.nextPageToken;

  return (
    <>
      <div className="page-head">
        <h1>Proofs</h1>
        <div className="filters">
          <select value={repo} onChange={(e) => setFilter("repo", e.target.value)} aria-label="Repository">
            <option value="">All repositories</option>
            {repoList.data?.repositories.map((r) => (
              <option key={r.id} value={r.fullName}>
                {r.fullName} ({r.proofCount})
              </option>
            ))}
            {repo && repoList.data && !repoList.data.repositories.some((r) => r.fullName === repo) && <option value={repo}>{repo}</option>}
          </select>
          {(app || (appList.data?.apps.length ?? 0) > 0) && (
            <select value={app} onChange={(e) => setFilter("app", e.target.value)} aria-label="App">
              <option value="">All apps</option>
              {appList.data?.apps.map((a) => (
                <option key={a.name} value={a.name}>
                  {a.name} ({a.proofCount})
                </option>
              ))}
              {app && !appList.data?.apps.some((a) => a.name.toLowerCase() === app.toLowerCase()) && <option value={app}>{app}</option>}
            </select>
          )}
          <select value={status} onChange={(e) => setFilter("status", e.target.value)} aria-label="Status">
            <option value={0}>Any status</option>
            <option value={ProofStatus.PASSED}>Passed</option>
            <option value={ProofStatus.FAILED}>Failed</option>
            <option value={ProofStatus.BLOCKED}>Blocked</option>
            <option value={ProofStatus.DRAFT}>Draft</option>
          </select>
          <select value={sensitivity} onChange={(e) => setFilter("data", e.target.value)} aria-label="Data">
            <option value={0}>Any data</option>
            <option value={Sensitivity.NON_PRODUCTION}>Synthetic only</option>
            <option value={Sensitivity.POSSIBLY_SENSITIVE}>Possibly sensitive</option>
          </select>
        </div>
      </div>
      {list.error ? (
        <ErrorBox error={list.error} retry={list.reload} />
      ) : (list.loading && !list.data) || (canSetUp && !agents.data && !agents.error) ? (
        <Loading />
      ) : items.length === 0 ? (
        <Empty title={filtered ? "No proofs match these filters" : activeAgents.length ? "Waiting for the first proof" : "No proofs yet"}>
          <p className="muted">
            {activeAgents.length ? (
              <>Ask {activeAgents.map((a) => a.name).join(" or ")} to prove a change on a pull request. </>
            ) : (
              <>
                Connect an AI agent in <a href="/settings" onClick={(e) => (e.preventDefault(), navigate("/settings"))}>Settings</a> and ask it to prove a
                change.{" "}
              </>
            )}
            Its proofs appear here and on the pull request.
          </p>
        </Empty>
      ) : (
        <>
          <ProofTable proofs={items} />
          {hasMore && (
            <button className="button" onClick={loadMore}>
              Load more
            </button>
          )}
        </>
      )}
    </>
  );
}
