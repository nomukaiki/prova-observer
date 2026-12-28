import { can } from "../roles";
import { useRef, useState, type ReactNode } from "react";
import { ProofFolder, ProofStatus, ReviewFilter, Sensitivity, type Proof, type ProofCounts } from "../gen/prova/v1/proof_pb";
import { access, date, proofs, repos } from "../api";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import { useAsync } from "../useAsync";
import { usePage } from "../analytics";
import { navigate, useLocation } from "../router";
import { Empty, ErrorBox, Link, Loading } from "../components/ui";
import { ProofList } from "../components/ProofList";
import { DeleteDialog, MoveDialog, PurgeDialog } from "../components/ProofActions";

/** The lists of proofs in the sidebar. Waiting for you holds the ones that need this person's
 * review (ADR 0056), and shows only while there are some. New and Ready are the inbox (ADR 0015): proofs
 * whose pull requests are still open; New only the ones this person has not opened yet.
 * Archived holds merged and closed ones, Deleted the trash (ADR 0022). */
export const views = [
  { key: "waiting", label: "Waiting for you", folder: ProofFolder.INBOX, unviewed: false },
  { key: "new", label: "New", folder: ProofFolder.INBOX, unviewed: true },
  { key: "", label: "Ready", folder: ProofFolder.INBOX, unviewed: false },
  { key: "archived", label: "Archived", folder: ProofFolder.ARCHIVED, unviewed: false },
  { key: "deleted", label: "Deleted", folder: ProofFolder.DELETED, unviewed: false },
] as const;
type View = (typeof views)[number];
const ready = views.find((v) => v.key === "")!;

const hints: Record<string, string> = {
  waiting: "Proofs that need your review.",
  new: "Proofs in the inbox you have not opened yet.",
  "": "Proofs whose pull requests are still open, or that have none.",
  archived: "Proofs whose pull requests were merged or closed, and proofs someone closed.",
  deleted: "Deleted proofs stay here for 30 days, then they are deleted for good.",
};

/** The same lists in an application without a repository, where reviews move proofs. */
const reviewHints: Record<string, string> = {
  ...hints,
  "": "Proofs waiting for your review, or for a new version from your agent.",
  archived: "Approved proofs, versions a newer one replaced, and proofs someone closed.",
};

/** An application that gained a repository: earlier proofs were finished by their review. */
const mixedHints: Record<string, string> = {
  ...hints,
  archived: "Proofs whose pull requests were merged or closed, and proofs finished by a review or closed by someone.",
};

function countOf(v: View, c?: ProofCounts): number | undefined {
  if (!c) return undefined;
  if (v.key === "waiting") return c.waitingForMe;
  if (v.key === "new") return c.inboxUnviewed;
  if (v.key === "") return c.inbox;
  if (v.key === "archived") return c.merged + c.closed;
  return c.deleted;
}

export const isPerson = (me: GetMeResponse) => me.kind === "user" || me.kind === "operator";

/** The proof filters a page reads from its URL. */
export function useProofQuery(me: GetMeResponse) {
  const { query } = useLocation();
  const person = isPerson(me);
  // People who are not persons (tokens) have no viewed state, so New is Ready for them.
  let view: View = views.find((v) => v.key === (query.get("folder") ?? "")) ?? ready;
  if (view.unviewed && !person) view = ready;
  return {
    query,
    view,
    person,
    canPublish: person && can(me, "publish"),
    repo: query.get("repo") ?? "",
    status: Number(query.get("status") ?? 0) as ProofStatus,
    sensitivity: Number(query.get("data") ?? 0) as Sensitivity,
    review: Number(query.get("review") ?? 0) as ReviewFilter,
    app: query.get("app") ?? "",
    withoutApp: query.get("noapp") === "1" && !query.get("app"),
  };
}
export type ProofQuery = ReturnType<typeof useProofQuery>;

/** href for path with one query parameter changed. */
export function withParam(path: string, query: URLSearchParams, k: string, v: string) {
  const q = new URLSearchParams(query);
  if (v && v !== "0") q.set(k, v);
  else q.delete(k);
  return `${path}${q.size ? "?" + q : ""}`;
}

/** New, Ready, Archived and Deleted, with how many proofs each holds. */
export function FolderNav({ path, pq, counts, active = true }: { path: string; pq: ProofQuery; counts?: ProofCounts; active?: boolean }) {
  return (
    <nav className="side-group" aria-label="Proofs">
      <h3>Proofs</h3>
      {views
        .filter((v) => pq.person || !v.unviewed)
        .filter((v) => v.key !== "waiting" || !!counts?.waitingForMe || (active && pq.view.key === v.key))
        .map((v) => {
          const n = countOf(v, counts);
          return (
            <Link key={v.key} to={withParam(path, pq.query, "folder", v.key)} className={`side-link ${active && pq.view.key === v.key ? "on" : ""}`}>
              {v.label}
              {n !== undefined && n > 0 && <span className={v.key === "new" || v.key === "waiting" ? "folder-new" : "folder-count"}>{n}</span>}
            </Link>
          );
        })}
    </nav>
  );
}

/** Status and data filters (and repository, when the page has several). */
export function ProofFilters({ path, pq, repositories }: { path: string; pq: ProofQuery; repositories?: { fullName: string; proofCount: number }[] }) {
  const set = (k: string, v: string) => navigate(withParam(path, pq.query, k, v));
  return (
    <div className="side-group side-filters">
      <h3>Filter</h3>
      {repositories && repositories.length > 1 && (
        <select value={pq.repo} onChange={(e) => set("repo", e.target.value)} aria-label="Repository">
          <option value="">All repositories</option>
          {repositories.map((r) => (
            <option key={r.fullName} value={r.fullName}>
              {r.fullName} ({r.proofCount})
            </option>
          ))}
          {pq.repo && !repositories.some((r) => r.fullName === pq.repo) && <option value={pq.repo}>{pq.repo}</option>}
        </select>
      )}
      <select value={pq.status} onChange={(e) => set("status", e.target.value)} aria-label="Status">
        <option value={0}>Any status</option>
        <option value={ProofStatus.PASSED}>Passed</option>
        <option value={ProofStatus.FAILED}>Failed</option>
        <option value={ProofStatus.BLOCKED}>Blocked</option>
        <option value={ProofStatus.DRAFT}>Draft</option>
      </select>
      <select value={pq.review} onChange={(e) => set("review", e.target.value)} aria-label="Review">
        <option value={0}>Any review</option>
        <option value={ReviewFilter.NOT_REVIEWED}>Not reviewed</option>
        <option value={ReviewFilter.APPROVED}>Approved</option>
        <option value={ReviewFilter.CHANGES_REQUESTED}>Changes requested</option>
        <option value={ReviewFilter.REJECTED}>Rejected</option>
      </select>
      <select value={pq.sensitivity} onChange={(e) => set("data", e.target.value)} aria-label="Data">
        <option value={0}>Any data</option>
        <option value={Sensitivity.NON_PRODUCTION}>Synthetic only</option>
        <option value={Sensitivity.POSSIBLY_SENSITIVE}>Possibly sensitive</option>
      </select>
    </div>
  );
}

/** Loads one view of proofs, with paging and the counts of every view. */
export function useProofList(pq: ProofQuery, app: string) {
  const [more, setMore] = useState<{ items: Proof[]; token: string }>({ items: [], token: "" });
  const withoutApp = pq.withoutApp && !app;
  const params = { repository: pq.repo, app, withoutApp, status: pq.status, sensitivity: pq.sensitivity, review: pq.review, folder: pq.view.folder, unviewedOnly: pq.view.unviewed, waitingForMe: pq.view.key === "waiting" };
  // A live reload (ADR 0025) fetches as many proofs as are on screen, so pages loaded with
  // "Load more" stay; a new view starts again at 50.
  const shown = useRef(0);
  const viewKey = [pq.repo, app, withoutApp, pq.status, pq.sensitivity, pq.review, pq.view.key].join("\u0000");
  const lastView = useRef(viewKey);
  const list = useAsync(
    async (signal) => {
      const sameView = lastView.current === viewKey;
      lastView.current = viewKey;
      const pageSize = sameView ? Math.min(200, Math.max(50, shown.current)) : 50;
      const res = await proofs.listProofs({ ...params, pageSize }, { signal });
      setMore({ items: [], token: "" });
      return res;
    },
    [pq.repo, app, withoutApp, pq.status, pq.sensitivity, pq.review, pq.view.key],
    ["proofs", "pulls"],
  );
  const loadMore = async () => {
    const token = more.token || list.data?.nextPageToken || "";
    const res = await proofs.listProofs({ ...params, pageSize: 50, pageToken: token });
    setMore((m) => ({ items: [...m.items, ...res.proofs], token: res.nextPageToken || "end" }));
  };
  const items = [...(list.data?.proofs ?? []), ...more.items];
  shown.current = items.length;
  const hasMore = more.token ? more.token !== "end" : !!list.data?.nextPageToken;
  return { list, items, hasMore, loadMore, params };
}

/** A sidebar beside the page's main column; on phones the sidebar goes on top. */
export function SideLayout({ side, children }: { side: ReactNode; children: ReactNode }) {
  return (
    <div className="side-layout">
      <aside className="side">{side}</aside>
      <div className="side-main">{children}</div>
    </div>
  );
}

/** The proofs of one view: selection, bulk actions and the empty states. */
export function ProofsPane({
  pq,
  data,
  filtered,
  onChange,
  empty,
  showApp = true,
  withoutRepository = false,
  gainedRepository = false,
}: {
  /** The application has no repository: say what its reviews do instead of its pull requests. */
  withoutRepository?: boolean;
  /** The application started without a repository and has one now. */
  gainedRepository?: boolean;
  showApp?: boolean;
  pq: ProofQuery;
  data: ReturnType<typeof useProofList>;
  filtered: boolean;
  onChange?: () => void;
  /** What to show when there are no proofs at all. */
  empty?: ReactNode;
}) {
  const { list, items, hasMore, loadMore, params } = data;
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [action, setAction] = useState<"" | "move" | "delete" | "purge">("");
  const person = pq.person;
  const view = pq.view;
  const counts = list.data?.counts;
  const total = counts ? counts.inbox + counts.merged + counts.closed + counts.deleted : undefined;
  const picked = items.filter((p) => selected.has(p.id));
  const all = items.length > 0 && picked.length === items.length;
  const trash = view.key === "deleted";
  const inbox = view.folder === ProofFolder.INBOX;
  const selection = {
    ids: selected,
    set: (ids: string[], on: boolean) =>
      setSelected((s) => {
        const n = new Set(s);
        for (const id of ids) on ? n.add(id) : n.delete(id);
        return n;
      }),
  };
  const done = () => {
    setAction("");
    setSelected(new Set());
    list.reload();
    onChange?.();
  };
  const markViewed = async (ids: string[], viewed: boolean) => {
    if (ids.length) await proofs.setProofsViewed({ ids, viewed });
    done();
  };
  // Every unviewed inbox proof that matches the filters, not only the loaded page.
  const markAllViewed = async () => {
    const res = await proofs.listProofs({ ...params, folder: ProofFolder.INBOX, unviewedOnly: true, pageSize: 200 });
    await markViewed(
      res.proofs.map((p) => p.id),
      true,
    );
  };
  const restore = async () => {
    for (const p of picked.filter((x) => x.canDelete)) await proofs.restoreProof({ id: p.id });
    done();
  };

  const head = (
    <div className="pane-head">
      <div>
        <h2>{view.label}</h2>
        <p className="muted small">{(withoutRepository ? reviewHints : gainedRepository ? mixedHints : hints)[view.key]}</p>
      </div>
      {inbox && person && view.key !== "waiting" && (counts?.inboxUnviewed ?? 0) > 0 && (
        <button className="link small" onClick={markAllViewed}>
          Mark all as viewed
        </button>
      )}
    </div>
  );

  if (list.error) return <ErrorBox error={list.error} retry={list.reload} />;
  if (list.loading && !list.data) return <Loading />;
  if (items.length === 0 && total === 0 && !filtered && empty) return <>{empty}</>;
  return (
    <>
      {head}
      {items.length === 0 ? (
        <Empty title={emptyTitle(view.key, filtered)}>
          <p className="muted">{emptyHint(view.key, withoutRepository)}</p>
        </Empty>
      ) : (
        <>
          {picked.length > 0 && (
            <div className="selection-bar" role="region" aria-label="Selected proofs">
              <span className="strong">{picked.length} selected</span>
              {trash ? (
                <>
                  <button className="button small" onClick={restore} disabled={!picked.some((p) => p.canDelete)}>
                    Restore
                  </button>
                  {pq.canPublish && (
                    <button className="button small" onClick={() => setAction("purge")}>
                      Delete forever…
                    </button>
                  )}
                </>
              ) : (
                <>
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
                  {pq.canPublish && (
                    <button className="button small" onClick={() => setAction("move")}>
                      Move to app…
                    </button>
                  )}
                  {pq.canPublish && (
                    <button className="button small" onClick={() => setAction("delete")}>
                      Delete…
                    </button>
                  )}
                </>
              )}
              <button className="link" onClick={() => setSelected(new Set())}>
                Clear
              </button>
            </div>
          )}
          <label className="select-all muted small">
            <input type="checkbox" checked={all} onChange={() => selection.set(items.map((p) => p.id), !all)} />
            {hasMore ? `Select the ${items.length} shown` : "Select all"}
          </label>
          <ProofList proofs={items} selection={selection} showViewed={person && inbox} showApp={showApp} />
          {hasMore && (
            <button className="button" onClick={loadMore}>
              Load more
            </button>
          )}
          {action === "move" && <MoveDialog proofs={picked} onClose={() => setAction("")} onDone={done} />}
          {action === "delete" && <DeleteDialog proofs={picked} onClose={() => setAction("")} onDone={done} />}
          {action === "purge" && <PurgeDialog proofs={picked} onClose={() => setAction("")} onDone={done} />}
        </>
      )}
      {trash && items.length > 0 && <p className="muted small">{trashNote(items)}</p>}
    </>
  );
}

function trashNote(items: Proof[]): string {
  const oldest = items.map((p) => date(p.deleteTime)).filter((d): d is Date => !!d).sort((a, b) => a.getTime() - b.getTime())[0];
  if (!oldest) return "";
  const purge = new Date(oldest.getTime() + 30 * 86400_000);
  return `The oldest is deleted for good on ${purge.toLocaleDateString(undefined, { day: "numeric", month: "long" })}.`;
}

function emptyTitle(key: string, filtered: boolean): string {
  const match = filtered ? " match these filters" : "";
  if (key === "waiting") return filtered ? "Nothing waiting for you matches these filters" : "Nothing waits for you";
  if (key === "new") return filtered ? "No new proofs match these filters" : "Nothing new";
  if (key === "archived") return filtered ? `No archived proofs${match}` : "Nothing archived yet";
  if (key === "deleted") return filtered ? `No deleted proofs${match}` : "Nothing in the trash";
  return filtered ? `No proofs${match}` : "Nothing ready";
}

function emptyHint(key: string, withoutRepository: boolean): string {
  if (withoutRepository && key === "archived") return "Proofs move here when you approve them, or when a newer version replaces them.";
  if (withoutRepository && key === "") return "You have reviewed everything your agents sent.";
  if (key === "waiting") return "Proofs that need your review appear here.";
  if (key === "new") return "You have opened every proof in the inbox.";
  if (key === "archived") return "Proofs move here when their pull requests are merged or closed, or when someone closes them.";
  if (key === "deleted") return "Deleted proofs can be restored from here for 30 days.";
  return "Every proof belongs to a merged or closed pull request.";
}

/** The "No app" choice of the application filter. App names are trimmed, so none is a space. */
const noApp = " ";

/** All proofs, across applications, for searching and filtering the whole team's work. */
export function Proofs({ me }: { me: GetMeResponse }) {
  usePage("All proofs");
  const pq = useProofQuery(me);
  const repoList = useAsync(() => repos.listRepositories({}), [], ["apps"]);
  const appList = useAsync(() => proofs.listApps({ repository: pq.repo }), [pq.repo], ["apps", "proofs"]);
  const data = useProofList(pq, pq.app);
  const agents = useAsync(async () => (isPerson(me) && me.scopes.includes("admin") ? access.listAgents({}) : undefined), [me], ["agents"]);
  const active = agents.data?.agents.filter((a) => !a.revokeTime) ?? [];
  const filtered = !!(pq.repo || pq.app || pq.withoutApp || pq.status || pq.sensitivity || pq.review);
  const path = "/proofs";
  const setApp = (v: string) => {
    const q = new URLSearchParams(pq.query);
    q.delete("app");
    q.delete("noapp");
    if (v === noApp) q.set("noapp", "1");
    else if (v) q.set("app", v);
    navigate(`${path}${q.size ? "?" + q : ""}`);
  };
  const apps = appList.data?.apps ?? [];

  return (
    <>
      <div className="page-head">
        <div>
          <h1>All proofs</h1>
          <p className="muted">Every application's proofs in one list, newest first.</p>
        </div>
      </div>
      <SideLayout
        side={
          <>
            <FolderNav path={path} pq={pq} counts={data.list.data?.counts} />
            <div className="side-group side-filters">
              <h3>Application</h3>
              <select value={pq.withoutApp ? noApp : pq.app} onChange={(e) => setApp(e.target.value)} aria-label="App">
                <option value="">All apps</option>
                <option value={noApp}>No app ({appList.data?.withoutAppCount ?? 0})</option>
                {apps.map((a) => (
                  <option key={a.name} value={a.name}>
                    {a.name} ({a.proofCount})
                  </option>
                ))}
                {pq.app && !apps.some((a) => a.name.toLowerCase() === pq.app.toLowerCase()) && <option value={pq.app}>{pq.app}</option>}
              </select>
            </div>
            <ProofFilters path={path} pq={pq} repositories={repoList.data?.repositories} />
          </>
        }
      >
        <ProofsPane
          pq={pq}
          data={data}
          filtered={filtered}
          onChange={appList.reload}
          empty={
            <Empty title={active.length ? "Waiting for the first proof" : "No proofs yet"}>
              <p className="muted">
                {active.length ? (
                  <>Ask {active.map((a) => a.name).join(" or ")} to prove a change on a pull request. </>
                ) : (
                  <>
                    Set up an application in <Link to="/">Applications</Link> and connect your coding agent.{" "}
                  </>
                )}
                Its proofs appear here and on the pull request.
              </p>
            </Empty>
          }
        />
      </SideLayout>
    </>
  );
}

/** Maps a link to the old proofs list (/?folder=merged&app=web) to All proofs. */
export function legacyProofsPath(query: URLSearchParams): string | undefined {
  const keys = ["folder", "app", "repo", "status", "data", "new"];
  if (!keys.some((k) => query.has(k))) return undefined;
  const q = new URLSearchParams(query);
  const f = q.get("folder");
  if (f === "merged" || f === "closed") q.set("folder", "archived");
  if (q.get("new") === "1") q.set("folder", "new");
  q.delete("new");
  return `/proofs${q.size ? "?" + q : ""}`;
}
