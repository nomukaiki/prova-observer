import { useState } from "react";
import { ProofFolder, ProofStatus, Sensitivity, type Proof, type ProofCounts } from "../gen/prova/v1/proof_pb";
import { access, proofs, repos } from "../api";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import { useAsync } from "../useAsync";
import { navigate, useLocation } from "../router";
import { Empty, ErrorBox, Link, Loading } from "../components/ui";
import { ProofList } from "../components/ProofList";
import { DeleteDialog, MoveDialog } from "../components/ProofActions";
import { Welcome } from "../components/Welcome";

const folders: { key: string; folder: ProofFolder; label: string }[] = [
  { key: "", folder: ProofFolder.INBOX, label: "Inbox" },
  { key: "merged", folder: ProofFolder.MERGED, label: "Merged" },
  { key: "closed", folder: ProofFolder.CLOSED, label: "Closed" },
];

export function Proofs({ me }: { me: GetMeResponse }) {
  const { query } = useLocation();
  // The inbox holds proofs whose pull requests are still open (or that have none); merged
  // and closed ones move to their own folders. People see which proofs they have not opened.
  const folderKey = query.get("folder") ?? "";
  const folder = (folders.find((f) => f.key === folderKey) ?? folders[0]).folder;
  const person = me.kind === "user" || me.kind === "operator";
  const unviewedOnly = person && query.get("new") === "1";
  const repo = query.get("repo") ?? "";
  const status = Number(query.get("status") ?? 0) as ProofStatus;
  const sensitivity = Number(query.get("data") ?? 0) as Sensitivity;
  const app = query.get("app") ?? "";
  const [more, setMore] = useState<{ items: Proof[]; token: string }>({ items: [], token: "" });
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [action, setAction] = useState<"" | "move" | "delete">("");

  const repoList = useAsync(() => repos.listRepositories({}), []);
  const appList = useAsync(() => proofs.listApps({ repository: repo }), [repo]);
  const params = { repository: repo, app, status, sensitivity, folder, unviewedOnly };
  const list = useAsync(async () => {
    setMore({ items: [], token: "" });
    setSelected(new Set());
    return proofs.listProofs({ ...params, pageSize: 50 });
  }, [repo, app, status, sensitivity, folder, unviewedOnly]);

  const setFilter = (k: string, v: string) => {
    const q = new URLSearchParams(query);
    if (v && v !== "0") q.set(k, v);
    else q.delete(k);
    navigate(`/${q.size ? "?" + q : ""}`);
  };
  const loadMore = async () => {
    const token = more.token || list.data?.nextPageToken || "";
    const res = await proofs.listProofs({ ...params, pageSize: 50, pageToken: token });
    setMore((m) => ({ items: [...m.items, ...res.proofs], token: res.nextPageToken || "end" }));
  };
  // People who can add agents and have neither agents nor proofs see the welcome instead.
  const canSetUp = (me.kind === "user" || me.kind === "operator") && me.scopes.includes("admin");
  const agents = useAsync(async () => (canSetUp ? access.listAgents({}) : undefined), [canSetUp]);
  const items = [...(list.data?.proofs ?? []), ...more.items];
  const filtered = !!(repo || app || status || sensitivity || unviewedOnly);
  const counts = list.data?.counts;
  const totalProofs = counts ? counts.inbox + counts.merged + counts.closed : undefined;
  const activeAgents = agents.data?.agents.filter((a) => !a.revokeTime) ?? [];
  const firstRun = canSetUp && !filtered && totalProofs === 0 && agents.data && activeAgents.length === 0;

  if (firstRun) return <Welcome mcpUrl={me.mcpUrl} onDone={agents.reload} />;
  const hasMore = more.token ? more.token !== "end" : !!list.data?.nextPageToken;
  const picked = items.filter((p) => selected.has(p.id));
  const selection = {
    ids: selected,
    set: (ids: string[], on: boolean) =>
      setSelected((s) => {
        const n = new Set(s);
        for (const id of ids) on ? n.add(id) : n.delete(id);
        return n;
      }),
  };
  // Group by app when the list is not already one app and some proofs have an app.
  const grouped = !app && items.some((p) => p.app);
  const done = () => {
    setAction("");
    list.reload();
    appList.reload();
  };
  const markViewed = async (ids: string[], viewed: boolean) => {
    if (ids.length) await proofs.setProofsViewed({ ids, viewed });
    setSelected(new Set());
    list.reload();
  };
  // Every unviewed inbox proof that matches the filters, not only the loaded page.
  const markAllViewed = async () => {
    const res = await proofs.listProofs({ ...params, folder: ProofFolder.INBOX, unviewedOnly: true, pageSize: 200 });
    await markViewed(
      res.proofs.map((p) => p.id),
      true,
    );
  };
  const inbox = folder === ProofFolder.INBOX;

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
      <FolderTabs
        counts={counts}
        current={folderKey}
        query={query}
        person={person}
        unviewedOnly={unviewedOnly}
        onMarkAll={inbox && person && (counts?.inboxUnviewed ?? 0) > 0 ? markAllViewed : undefined}
      />
      {list.error ? (
        <ErrorBox error={list.error} retry={list.reload} />
      ) : (list.loading && !list.data) || (canSetUp && !agents.data && !agents.error) ? (
        <Loading />
      ) : items.length === 0 && (totalProofs ?? 0) > 0 ? (
        <Empty title={emptyTitle(folder, unviewedOnly, filtered)}>
          <p className="muted">{emptyHint(folder, unviewedOnly)}</p>
        </Empty>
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
          {picked.length > 0 && (
            <div className="selection-bar" role="region" aria-label="Selected proofs">
              <span className="strong">{picked.length} selected</span>
              {person && picked.some((p) => !p.viewed) && (
                <button className="button small" onClick={() => markViewed([...selected], true)}>
                  Mark as viewed
                </button>
              )}
              {person && picked.some((p) => p.viewed) && (
                <button className="button small" onClick={() => markViewed([...selected], false)}>
                  Mark as new
                </button>
              )}
              <button className="button small" onClick={() => setAction("move")}>
                Move to app…
              </button>
              <button className="button small" onClick={() => setAction("delete")}>
                Delete…
              </button>
              <button className="link" onClick={() => setSelected(new Set())}>
                Clear
              </button>
            </div>
          )}
          <ProofList proofs={items} grouped={grouped} selection={selection} showViewed={person && inbox} />
          {hasMore && (
            <button className="button" onClick={loadMore}>
              Load more
            </button>
          )}
          {action === "move" && <MoveDialog proofs={picked} onClose={() => setAction("")} onDone={done} />}
          {action === "delete" && <DeleteDialog proofs={picked} onClose={() => setAction("")} onDone={done} />}
        </>
      )}
    </>
  );
}

function emptyTitle(folder: ProofFolder, unviewedOnly: boolean, filtered: boolean): string {
  if (folder === ProofFolder.MERGED) return filtered ? "No merged proofs match these filters" : "No merged proofs yet";
  if (folder === ProofFolder.CLOSED) return filtered ? "No closed proofs match these filters" : "No closed proofs";
  return unviewedOnly ? "Nothing new" : "Inbox zero";
}

function emptyHint(folder: ProofFolder, unviewedOnly: boolean): string {
  if (folder === ProofFolder.MERGED) return "Proofs move here when every pull request they prove is merged.";
  if (folder === ProofFolder.CLOSED) return "Proofs move here when their pull requests are closed without merging.";
  if (unviewedOnly) return "You have opened every proof in the inbox.";
  return "Every proof belongs to a merged or closed pull request.";
}

/** Inbox, Merged and Closed, with how many proofs each holds and how many in the inbox are
 * new to this person. */
function FolderTabs({
  counts,
  current,
  query,
  person,
  unviewedOnly,
  onMarkAll,
}: {
  counts?: ProofCounts;
  current: string;
  query: URLSearchParams;
  person: boolean;
  unviewedOnly: boolean;
  onMarkAll?: () => void;
}) {
  const href = (k: string, v: string) => {
    const q = new URLSearchParams(query);
    if (v) q.set(k, v);
    else q.delete(k);
    if (k === "folder") q.delete("new");
    return `/${q.size ? "?" + q : ""}`;
  };
  const n = (f: ProofFolder) => (counts ? (f === ProofFolder.INBOX ? counts.inbox : f === ProofFolder.MERGED ? counts.merged : counts.closed) : undefined);
  const fresh = counts?.inboxUnviewed ?? 0;
  return (
    <div className="folder-bar">
      <nav className="folders" aria-label="Folders">
        {folders.map((f) => (
          <Link key={f.key} to={href("folder", f.key)} className={`folder ${current === f.key ? "on" : ""}`}>
            {f.label}
            {n(f.folder) !== undefined && <span className="folder-count">{n(f.folder)}</span>}
            {f.folder === ProofFolder.INBOX && person && fresh > 0 && <span className="folder-new">{fresh} new</span>}
          </Link>
        ))}
      </nav>
      {person && current === "" && (
        <div className="folder-tools">
          {onMarkAll && (
            <button className="link small" onClick={onMarkAll}>
              Mark all as viewed
            </button>
          )}
          <Link to={href("new", unviewedOnly ? "" : "1")} className={`chip ${unviewedOnly ? "on" : ""}`}>
            New only
          </Link>
        </div>
      )}
    </div>
  );
}
