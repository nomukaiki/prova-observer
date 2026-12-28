import { can } from "../roles";
import { proofs, comments, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { usePage } from "../analytics";
import { keepEvidenceUrls } from "../stableUrls";
import { ago, envLabel, isSensitive, shortSha } from "../format";
import { Link, Loading, MoveIcon, PRState, RepoLinks, SensitivityBadge, StatusBadge, TrashIcon, useMenu } from "../components/ui";
import { EvidenceGroup, isMedia } from "../components/Evidence";
import { ImageViewer } from "../components/ImageViewer";
import { VideoViewer } from "../components/VideoViewer";
import { CommentsSection } from "../components/Comments";
import { Reviewers } from "../components/People";
import { ProofLanes } from "../components/ReviewLanes";
import { brokenChecks, Regression, regressionShown } from "../components/Regression";
import { LaneNames } from "../components/LanePill";
import { AgentBox, agentBoxNeeded, ReplacedBanner, ReplacedIcon, ReviewBanner, ReviewButtons, ReviewDialog, SupersedeLinks } from "../components/ProofReview";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { EvidenceKind, type Evidence } from "../gen/prova/v1/evidence_pb";
import { ProofFolder, ProofStatus, RegressionCheckState, ReviewVerdict, type Proof } from "../gen/prova/v1/proof_pb";
import { ProofApp } from "../components/ProofApp";
import { DeleteDialog, MoveDialog, PurgeDialog } from "../components/ProofActions";
import { cameFrom, navigate, useLocation } from "../router";
import { useEffect, useRef, useState } from "react";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import { MissingProof, ProofInBox } from "../components/Quantum";
import { Markdown } from "../components/Markdown";

export function ProofDetail({ id, me }: { id: string; me: GetMeResponse }) {
  // Live reloads keep the evidence links already on screen, so images don't load again.
  const res = useAsync(() => proofs.getProof({ id }).then((r) => (keepEvidenceUrls(r.proof?.evidence), keepEvidenceUrls(r.proof?.regression?.results.flatMap((x) => x.approvedPreviews)), r)), [id], ["proofs", "pulls"]);
  const [action, setAction] = useState<"" | "move" | "delete" | "purge">("");
  const [asking, setAsking] = useState<ReviewVerdict>(ReviewVerdict.UNSPECIFIED);
  const [shot, setShot] = useState(-1);
  // The video open in the video viewer, and where it starts (seconds).
  const [clip, setClip] = useState<{ i: number; at?: number }>({ i: -1 });
  const [focus, setFocus] = useState<string | undefined>();
  // A proof in the trash opened from a link (a pull request, a new tab) shows the box first;
  // opened from a list in the app, it shows the proof.
  const [peek, setPeek] = useState(() => cameFrom() !== undefined);
  // The open tab, kept in the address (?tab=) so a reload or a shared link opens it again.
  const [tab, setTab] = useState<Tab>(() => {
    const t = new URLSearchParams(window.location.search).get("tab") as Tab | null;
    return t && tabIds.includes(t) ? t : "evidence";
  });
  const pick = (t: Tab) => {
    setTab(t);
    const u = new URL(window.location.href);
    if (t === "evidence") u.searchParams.delete("tab");
    else u.searchParams.set("tab", t);
    window.history.replaceState(window.history.state, "", u.pathname + u.search + u.hash);
  };
  // Links to #comments (the open comments and blockers labels) open the Comments tab.
  const toComments = (ev: React.MouseEvent) => {
    const a = (ev.target as HTMLElement).closest?.('a[href="#comments"]');
    if (!a) return;
    ev.preventDefault();
    pick("comments");
    requestAnimationFrame(() => document.getElementById("comments")?.scrollIntoView({ behavior: "smooth", block: "start" }));
  };
  const thread = useAsync(() => comments.listComments({ proofId: id }), [id], ["comments"]);
  const threads = thread.data?.comments ?? [];
  // Opening a proof marks it viewed for this person.
  const person = me.kind === "user" || me.kind === "operator";
  const canReview = person && can(me, "review");
  const canPublish = person && can(me, "publish");
  const admin = me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const loaded = res.data?.proof;
  usePage(loaded && !res.error && (loaded.folder !== ProofFolder.DELETED || peek) ? "Proof" : undefined);
  useEffect(() => {
    if (person && loaded && !loaded.viewed) proofs.setProofsViewed({ ids: [loaded.id], viewed: true }).catch(() => {});
  }, [person, loaded]);
  // A review given from the bottom bar scrolls to its outcome, shown under that bar.
  const actedAtEnd = useRef(false);
  useEffect(() => {
    if (!actedAtEnd.current || !loaded?.review) return;
    actedAtEnd.current = false;
    document.querySelector(".end-status")?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [loaded]);
  // A link to a comment (?comment=<id>, from Slack): open its screenshot at the pin, or
  // scroll to the thread, once the proof and its comments are loaded.
  const { query } = useLocation();
  const linked = query.get("comment");
  const followed = useRef("");
  useEffect(() => {
    if (!linked || !loaded || !thread.data || followed.current === linked) return;
    followed.current = linked;
    const t = thread.data.comments.find((c) => c.id === linked || c.replies.some((r) => r.id === linked));
    if (!t) return;
    const i = t.evidenceId ? shotsOf(loaded).findIndex((s) => s.id === t.evidenceId) : -1;
    if (i >= 0) {
      setFocus(t.id);
      setShot(i);
      return;
    }
    const vi = t.evidenceId ? videosOf(loaded).findIndex((s) => s.id === t.evidenceId) : -1;
    if (vi >= 0) {
      setFocus(t.id);
      setClip({ i: vi });
      return;
    }
    setTab("comments");
    setTimeout(() => {
      const el = document.getElementById(`comment-${linked}`) ?? document.getElementById(`comment-${t.id}`);
      el?.scrollIntoView({ behavior: "smooth", block: "center" });
      el?.classList.add("linked");
    }, 50);
  }, [linked, loaded, thread.data]);
  // Where the proof is listed: its application's page, or All proofs.
  const home = loaded?.app ? `/apps/${encodeURIComponent(loaded.app)}` : "/proofs";
  // The list the person opened the proof from (with its view and filters), else home.
  const back = () => navigate(cameFrom() ?? home);
  const restore = async () => {
    await proofs.restoreProof({ id });
    res.reload();
  };
  if (res.error) return <MissingProof id={id} error={res.error} retry={res.reload} />;
  if (!res.data?.proof) return <Loading />;
  const p = res.data.proof;
  const trashed = p.folder === ProofFolder.DELETED;
  if (trashed && !peek) return <ProofInBox p={p} until={purgeDate(p.deleteTime)} onOpen={() => setPeek(true)} onRestore={restore} />;
  const general = p.evidence.filter((e) => e.step === 0 || e.step > p.steps.length);
  const stepOf = (e: Evidence) => stepOfIn(p, e);
  const shots = shotsOf(p);
  const videos = videosOf(p);
  const open = (e: Evidence, at?: number) => {
    setFocus(undefined);
    if (e.kind === EvidenceKind.VIDEO) setClip({ i: videos.findIndex((v) => v.id === e.id), at });
    else setShot(shots.findIndex((s) => s.id === e.id));
  };
  // Opens the viewer on a comment's screenshot, zoomed to its pin, or on its video at the
  // moment it is about.
  const openPin = (t: Comment) => {
    const i = shots.findIndex((s) => s.id === t.evidenceId);
    const vi = videos.findIndex((v) => v.id === t.evidenceId);
    if (i < 0 && vi < 0) return;
    setFocus(t.id);
    if (i >= 0) setShot(i);
    else setClip({ i: vi });
  };
  const openCount = thread.data?.openCount ?? p.openCommentCount;
  const bar = (where: "top" | "bottom") => (
    <ActionBar
      where={where}
      p={p}
      meId={me.id}
      canReview={canReview}
      canPublish={canPublish}
      trashed={trashed}
      onAction={setAction}
      onAsk={(v) => ((actedAtEnd.current = where === "bottom"), setAsking(v))}
      onRestore={restore}
      onChange={() => ((actedAtEnd.current = where === "bottom"), res.reload())}
    />
  );
  const jump = (n: number) => (ev: React.MouseEvent) => {
    ev.preventDefault();
    document.getElementById(`step-${n}`)?.scrollIntoView({ behavior: "smooth", block: "start" });
  };

  const handoff = !trashed && agentBoxNeeded(p, openCount);
  const broken = brokenChecks(p);
  const scenario = !!(p.preconditions || p.expectedResult || p.actualResult);
  const tabs: { id: Tab; label: string; count?: number }[] = [
    { id: "evidence", label: "Evidence", count: p.evidence.length || undefined },
    ...(regressionShown(p) ? [{ id: "regression" as Tab, label: "Regression", count: broken || undefined }] : []),
    ...(scenario ? [{ id: "scenario" as Tab, label: "Scenario" }] : []),
    { id: "comments", label: "Comments", count: openCount || undefined },
    { id: "details", label: "Details" },
  ];
  const shown: Tab = tabs.some((t) => t.id === tab) ? tab : "evidence";

  return (
    <article className={`proof${p.supersededBy.length > 0 ? " is-replaced" : ""}`} onClickCapture={toComments}>
      {/* Page header (Atlassian page header pattern): where the proof lives, its title, the
          few labels that say where it stands, then its actions. Everything else waits in
          the Details tab. */}
      <ProofApp p={p} me={me} canAssign={canPublish && !trashed} onChange={res.reload} />
      {/* A replaced proof says so before anything else on the page, so nobody reviews it by
          mistake (ADR 0047). */}
      <ReplacedBanner p={p} />
      <header className={`proof-head${p.supersededBy.length > 0 ? " is-replaced" : ""}`}>
        <h1>{p.title}</h1>
        {trashed && (
          <div className="banner warn trash-banner" role="status">
            <span>
              <strong>This proof is deleted.</strong> It stays in Deleted until {purgeDate(p.deleteTime)}, then it is deleted for good with its evidence.
            </span>
          </div>
        )}
        {action === "move" && <MoveDialog proofs={[p]} onClose={() => setAction("")} onDone={() => (setAction(""), res.reload())} />}
        {action === "delete" && <DeleteDialog proofs={[p]} onClose={() => setAction("")} onDone={back} />}
        {action === "purge" && <PurgeDialog proofs={[p]} onClose={() => setAction("")} onDone={back} />}
        {asking !== ReviewVerdict.UNSPECIFIED && (
          <ReviewDialog p={p} verdict={asking} threads={threads} onClose={() => setAsking(ReviewVerdict.UNSPECIFIED)} onDone={() => (setAsking(ReviewVerdict.UNSPECIFIED), res.reload())} />
        )}
        <div className="proof-status">
          <StatusBadge status={p.status} />
          {p.closeTime && (
            <span className="badge closed-badge" title={`Closed by ${p.closedBy?.displayName ?? "someone"} ${ago(date(p.closeTime))}`}>
              closed
            </span>
          )}
          {p.supersededBy.length > 0 && (
            <span className="badge superseded" title="A newer proof replaces this one">
              <ReplacedIcon /> replaced
            </span>
          )}
          {p.round > 1 && (
            <span className="pill" title="How many times this change has been proven: one more than the proof it replaces">
              Round {p.round}
            </span>
          )}
          {p.supersedes && (
            <Link to={`/proofs/${p.supersedes.id}`} className="pill replaces-pill" title={`Replaces “${p.supersedes.title}”`}>
              <span aria-hidden>←</span> Replaces <span className="replaces-title">{p.supersedes.title}</span>
            </Link>
          )}
          {p.openBlockerCount > 0 && (
            <a className="pill blocker-pill" href="#comments" title="Open comments marked blocker: the proof cannot be approved until they are resolved">
              {p.openBlockerCount} blocker{p.openBlockerCount === 1 ? "" : "s"}
            </a>
          )}
          {broken > 0 && (
            <button type="button" className="pill blocker-pill" title="Approved behaviour this change breaks" onClick={() => pick("regression")}>
              {broken} regression{broken === 1 ? "" : "s"}
            </button>
          )}
          <PullChips p={p} />
          <VersionChip p={p} />
        </div>
        {bar("top")}
        {!trashed && <Reviewers p={p} meId={me.id} canAsk={canReview} onChange={res.reload} />}
        <ReviewBanner p={p} />
        <ProofLanes p={p} canReview={canReview && !trashed} onChange={res.reload} />
        {handoff && <AgentBox p={p} openComments={openCount} admin={admin} canPost={canReview} onChange={res.reload} />}
      </header>

      {isSensitive(p.sensitivity) && p.evidence.length > 0 && (
        <div className="banner warn">Some evidence is not flagged as synthetic data and may contain real user or customer data. Handle it accordingly.</div>
      )}

      {p.summary && <Summary text={p.summary} />}

      {/* Tabs (Atlassian tabs): the evidence first, the rest one tap away. */}
      <div className="proof-tabs" role="tablist" aria-label="Proof sections">
        {tabs.map((t) => (
          <button
            key={t.id}
            type="button"
            role="tab"
            id={`tab-${t.id}`}
            aria-selected={shown === t.id}
            aria-controls={`panel-${t.id}`}
            tabIndex={shown === t.id ? 0 : -1}
            className={`proof-tab${shown === t.id ? " on" : ""}`}
            onClick={() => pick(t.id)}
            onKeyDown={(ev) => {
              const i = tabs.findIndex((x) => x.id === t.id);
              const next = ev.key === "ArrowRight" ? tabs[(i + 1) % tabs.length] : ev.key === "ArrowLeft" ? tabs[(i + tabs.length - 1) % tabs.length] : undefined;
              if (!next) return;
              ev.preventDefault();
              pick(next.id);
              document.getElementById(`tab-${next.id}`)?.focus();
            }}
          >
            {t.label}
            {t.count !== undefined && <span className="folder-count">{t.count}</span>}
          </button>
        ))}
      </div>

      <div className="proof-panel" role="tabpanel" id={`panel-${shown}`} aria-labelledby={`tab-${shown}`}>
        {shown === "evidence" && (
          <>
            {p.steps.length > 0 && (
              <section className="steps-section">
                {p.steps.length > 2 && (
                  <ol className="step-index" aria-label="Jump to step">
                    {p.steps.map((s, i) => (
                      <li key={i}>
                        <a href={`#step-${i + 1}`} onClick={jump(i + 1)}>
                          <span className="step-n">{i + 1}</span>
                          <span className="step-index-text">{s.action}</span>
                        </a>
                      </li>
                    ))}
                  </ol>
                )}
                <ol className="steps">
                  {p.steps.map((s, i) => (
                    <li key={i} id={`step-${i + 1}`} className="step">
                      <span className="step-n" aria-hidden>
                        {i + 1}
                      </span>
                      <div className="step-body">
                        <div className="step-head">
                          <span className="sr-only">Step {i + 1}: </span>
                          <span className="step-action">{s.action}</span>
                          {s.status !== 0 && <StatusBadge status={s.status} />}
                        </div>
                        {(s.expected || s.actual) && (
                          <dl className="step-io">
                            {s.expected && (
                              <>
                                <dt>Expected</dt>
                                <dd>{s.expected}</dd>
                              </>
                            )}
                            {s.actual && (
                              <>
                                <dt>Actual</dt>
                                <dd>{s.actual}</dd>
                              </>
                            )}
                          </dl>
                        )}
                        <EvidenceGroup items={p.evidence.filter((e) => e.step === i + 1)} onOpen={open} threads={threads} onOpenPin={openPin} />
                      </div>
                    </li>
                  ))}
                </ol>
              </section>
            )}
            {general.length > 0 && (
              <section>
                {p.steps.length > 0 && <h2>More evidence</h2>}
                <EvidenceGroup items={general} onOpen={open} threads={threads} onOpenPin={openPin} />
              </section>
            )}
            {p.evidence.length === 0 && p.steps.length === 0 && <p className="muted">No evidence attached yet.</p>}
          </>
        )}

        {shown === "regression" && <Regression p={p} onOpen={open} />}

        {shown === "scenario" && (
          <dl className="proof-facts">
            {p.preconditions && (
              <>
                <dt>Preconditions</dt>
                <dd className="pre">{p.preconditions}</dd>
              </>
            )}
            <dt>Expected</dt>
            <dd className="pre">{p.expectedResult || "—"}</dd>
            <dt>Actual</dt>
            <dd className={`pre ${p.status === ProofStatus.FAILED ? "bad" : ""}`}>{p.actualResult || "—"}</dd>
          </dl>
        )}

        {shown === "comments" && (
          <LaneNames.Provider value={Object.fromEntries(p.lanes.map((l) => [l.laneId, l.name]))}>
            <CommentsSection proofId={p.id} threads={threads} evidence={p.evidence} stepOf={stepOf} onChange={thread.reload} onOpenPin={openPin} />
          </LaneNames.Provider>
        )}

        {shown === "details" && <Details p={p} />}
      </div>

      {shown === "evidence" && (p.steps.length > 0 || p.evidence.length > 0) && (
        <>
          {bar("bottom")}
          {/* Once the proof is reviewed, its outcome and the hand-off to the agent repeat under
              the bottom action bar, so a review given there shows its outcome where it was given. */}
          {p.review && !trashed && (
            <section className="end-status" aria-label="Review outcome">
              <ReviewBanner p={p} />
              {handoff && <AgentBox p={p} openComments={openCount} admin={admin} canPost={canReview} onChange={res.reload} />}
            </section>
          )}
        </>
      )}
      {shot >= 0 && (
        <ImageViewer
          shots={shots}
          index={shot}
          onIndex={setShot}
          onClose={() => setShot(-1)}
          label={(e) => (stepOf(e) ? `Step ${stepOf(e)}` : "Evidence")}
          proofId={p.id}
          threads={threads}
          onChange={thread.reload}
          focus={focus}
          steps={p.steps}
        />
      )}
      {clip.i >= 0 && (
        <VideoViewer
          videos={videos}
          index={clip.i}
          onIndex={(i) => (setFocus(undefined), setClip({ i }))}
          onClose={() => setClip({ i: -1 })}
          label={(e) => (stepOf(e) ? `Step ${stepOf(e)}` : "Evidence")}
          proofId={p.id}
          threads={threads}
          onChange={thread.reload}
          focus={focus}
          start={clip.at}
          steps={p.steps}
        />
      )}
    </article>
  );
}

type Tab = "evidence" | "regression" | "scenario" | "comments" | "details";
const tabIds: Tab[] = ["evidence", "regression", "scenario", "comments", "details"];

/** The proof's pull requests as compact chips (number and state, linking to GitHub); the
 *  repository and the pull request's title are in Details. */
function PullChips({ p }: { p: Proof }) {
  const pulls = p.links.filter((l) => l.pullRequestNumber > 0);
  return (
    <>
      {pulls.map((l) => (
        <a
          key={`${l.repository}#${l.pullRequestNumber}`}
          className="pull-chip"
          href={l.pullRequestUrl || `https://github.com/${l.repository}/pull/${l.pullRequestNumber}`}
          target="_blank"
          rel="noreferrer"
          title={`${l.repository}#${l.pullRequestNumber}${l.pullRequestTitle ? `: ${l.pullRequestTitle}` : ""} (opens GitHub)`}
        >
          PR #{l.pullRequestNumber}
          <PRState state={l.pullRequestState} />
        </a>
      ))}
    </>
  );
}

/** What was tested when there is no pull request: the version's name, linking to where people
 *  can open it. */
function VersionChip({ p }: { p: Proof }) {
  const url = /^https?:\/\//i.test(p.environment?.url ?? "") ? p.environment!.url : "";
  const label = p.version || (url && p.withoutRepository ? "Open it" : "");
  if (!label) return null;
  if (!url) return <span className="pull-chip version-chip static">{label}</span>;
  return (
    <a className="pull-chip version-chip" href={url} target="_blank" rel="noreferrer" title={`Open ${url}`}>
      {label} <span aria-hidden>↗</span>
    </a>
  );
}

/** The proof's summary, cut to a few lines with Show more when it is long. */
function Summary({ text }: { text: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [long, setLong] = useState(false);
  const [more, setMore] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setLong(el.scrollHeight > el.clientHeight + 4);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [text]);
  return (
    <div className="summary-wrap">
      <div ref={ref} className={`summary-clip${more ? "" : " clamped"}${long && !more ? " faded" : ""}`} id="proof-summary">
        <Markdown className="summary" text={text} />
      </div>
      {(long || more) && (
        <button type="button" className="link small show-more" aria-expanded={more} aria-controls="proof-summary" onClick={() => setMore(!more)}>
          {more ? "Show less" : "Show more"}
        </button>
      )}
    </div>
  );
}

/** Everything about the proof that a reviewer reads only when they need it. */
function Details({ p }: { p: Proof }) {
  const env = p.environment;
  const created = date(p.createTime);
  const updated = date(p.updateTime);
  return (
    <dl className="proof-facts">
      <dt>{p.links.some((l) => l.pullRequestNumber > 0) ? "Pull request" : "Repository"}</dt>
      <dd>
        <RepoLinks links={p.links} prTitles />
      </dd>
      {env && (env.kind !== 0 || env.label || env.url) && (
        <>
          <dt>Environment</dt>
          <dd>
            {[envLabel[env.kind], env.label].filter(Boolean).join(" · ")}
            {env.url && (
              <div>
                <a href={env.url} target="_blank" rel="noreferrer">
                  {env.url} ↗
                </a>
              </div>
            )}
          </dd>
        </>
      )}
      {p.version && (
        <>
          <dt>Version</dt>
          <dd>{p.version}</dd>
        </>
      )}
      {p.commitSha && (
        <>
          <dt>Commit</dt>
          <dd>
            <code title={p.commitSha}>{shortSha(p.commitSha)}</code>
          </dd>
        </>
      )}
      <dt>Author</dt>
      <dd>{p.author?.displayName || "Unknown"}</dd>
      {created && (
        <>
          <dt>Created</dt>
          <dd title={created.toLocaleString()}>{ago(created)}</dd>
        </>
      )}
      {updated && (!created || updated.getTime() - created.getTime() > 60_000) && (
        <>
          <dt>Updated</dt>
          <dd title={updated.toLocaleString()}>{ago(updated)}</dd>
        </>
      )}
      {p.closeTime && (
        <>
          <dt>Closed</dt>
          <dd>
            by {p.closedBy?.displayName || "someone"} · {ago(date(p.closeTime))}
          </dd>
        </>
      )}
      <dt>Data</dt>
      <dd>
        <SensitivityBadge sensitivity={p.sensitivity} />
      </dd>
      {p.supersedes && (
        <>
          <dt>Replaces</dt>
          <dd>
            <SupersedeLinks p={p} newer={false} />
          </dd>
        </>
      )}
      {p.regressionCheck !== RegressionCheckState.UNSPECIFIED && (
        <>
          <dt>Regression check</dt>
          <dd>{p.regressionCheck === RegressionCheckState.ACTIVE ? "Yes, later changes are checked against it" : "No, taken out"}</dd>
        </>
      )}
      <dt>Proof id</dt>
      <dd>
        <code className="proof-id">{p.id}</code>
      </dd>
    </dl>
  );
}

/** The proof's actions, at the top of the page and again at the end of the evidence, where a
 * reviewer finishes reading. The review on the left (Approve, Request changes, Reject); the
 * rarer actions (Close or Reopen, Move, Delete) wait in a More actions menu on the right, so
 * the review stays the one obvious thing to do (Restore and Delete forever in the trash). */
function ActionBar({
  where,
  p,
  meId,
  canReview,
  canPublish,
  trashed,
  onAction,
  onAsk,
  onRestore,
  onChange,
}: {
  where: "top" | "bottom";
  p: Proof;
  meId: string;
  canReview: boolean;
  canPublish: boolean;
  trashed: boolean;
  onAction: (a: "move" | "delete" | "purge") => void;
  onAsk: (v: ReviewVerdict) => void;
  onRestore: () => void;
  onChange: () => void;
}) {
  // A viewer has nothing to do here, so show no empty bar; a review's outcome still shows.
  const reviewed = !!p.review && p.review.verdict !== ReviewVerdict.UNSPECIFIED;
  if (trashed ? !p.canDelete : !(canReview || canPublish || p.canDelete || reviewed)) return null;
  return (
    <div className={`action-bar ${where}`} role="toolbar" aria-label={where === "top" ? "Proof actions" : "Proof actions (end of proof)"}>
      {!trashed ? <ReviewButtons p={p} meId={meId} canReview={canReview} onAsk={onAsk} onChange={onChange} /> : <div />}
      <div className="action-bar-right">
        {trashed ? (
          p.canDelete && (
            <>
              <button className="button small" onClick={onRestore}>
                Restore
              </button>
              <button className="button small" onClick={() => onAction("purge")}>
                Delete forever…
              </button>
            </>
          )
        ) : (
          (canReview || canPublish || p.canDelete) && <MoreMenu p={p} canClose={canReview} canMove={canPublish} onAction={onAction} onChange={onChange} />
        )}
      </div>
    </div>
  );
}

/** Close or Reopen, Move and Delete behind one "…" button. */
function MoreMenu({ p, canClose, canMove, onAction, onChange }: { p: Proof; canClose: boolean; canMove: boolean; onAction: (a: "move" | "delete") => void; onChange: () => void }) {
  const { open, setOpen, ref } = useMenu();
  const closed = !!p.closeTime;
  const toggleClosed = async () => {
    setOpen(false);
    try {
      await proofs.closeProof({ id: p.id, reopen: closed });
      onChange();
    } catch (e) {
      window.alert(errorMessage(e));
    }
  };
  const isCheck = p.regressionCheck === RegressionCheckState.ACTIVE;
  const toggleCheck = async () => {
    try {
      await proofs.setRegressionCheck({ id: p.id, excluded: isCheck });
      onChange();
    } catch (e) {
      window.alert(errorMessage(e));
    }
  };
  const item = (label: string, hint: string, run: () => void, icon: React.ReactNode, cls = "") => (
    <button type="button" role="menuitem" className={`menu-item ${cls}`} title={hint} onClick={() => (setOpen(false), run())}>
      <span className="menu-icon" aria-hidden>
        {icon}
      </span>
      {label}
    </button>
  );
  return (
    <div className="more-menu" ref={ref}>
      <button type="button" className="button small icon-only" aria-haspopup="menu" aria-expanded={open} aria-label="More actions" title="More actions" onClick={() => setOpen(!open)}>
        <MoreIcon />
      </button>
      {open && (
        <div className="more-pop" role="menu" aria-label="More actions">
          {canClose && item(closed ? "Reopen" : "Close proof", closed ? "Back to the inbox" : "Move it to Closed, whatever its review", toggleClosed, <CloseIcon />)}
          {canClose &&
            p.regressionCheck !== RegressionCheckState.UNSPECIFIED &&
            item(
              isCheck ? "Stop checking for regressions" : "Check for regressions",
              isCheck ? "Later changes are no longer checked against this proof" : "Later changes are checked against this proof",
              toggleCheck,
              <CheckIcon />,
            )}
          {canMove && item(p.app ? "Move to another app…" : "Add to an app…", "Change the application this proof belongs to", () => onAction("move"), <MoveIcon />)}
          {p.canDelete && item("Delete…", "Move it to Deleted for 30 days", () => onAction("delete"), <TrashIcon />, "danger")}
        </div>
      )}
    </div>
  );
}

/** Three dots, the usual sign for more actions. */
function MoreIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden>
      <circle cx="3" cy="8" r="1.5" />
      <circle cx="8" cy="8" r="1.5" />
      <circle cx="13" cy="8" r="1.5" />
    </svg>
  );
}

/** Close: a circle with a slash, as for closing a pull request or an issue. */
function CloseIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" aria-hidden>
      <circle cx="8" cy="8" r="6.25" />
      <path d="M3.6 12.4 12.4 3.6" />
    </svg>
  );
}

/** Regression check: a tick inside a repeat arrow. */
function CheckIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M14 8a6 6 0 1 1-2-4.5M14 2v3h-3" />
      <path d="m5.5 8 1.8 1.8L10.5 6.5" />
    </svg>
  );
}

/** The day a proof in the trash is deleted for good (30 days after it was deleted). */
function purgeDate(t?: Parameters<typeof date>[0]): string {
  const d = date(t);
  if (!d) return "30 days after it was deleted";
  return new Date(d.getTime() + 30 * 86400_000).toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric" });
}

const stepOfIn = (p: Proof, e: Evidence) => (e.step >= 1 && e.step <= p.steps.length ? e.step : 0);

/** Every video in page order, for the video viewer's previous / next. */
function videosOf(p: Proof) {
  return [...p.evidence]
    .filter((e) => e.kind === EvidenceKind.VIDEO && isMedia(e))
    .sort((a, b) => (stepOfIn(p, a) || Infinity) - (stepOfIn(p, b) || Infinity));
}

/** Every screenshot in page order, for the lightbox's previous / next. */
function shotsOf(p: Proof) {
  return [...p.evidence]
    .filter((e) => e.kind === EvidenceKind.SCREENSHOT && isMedia(e))
    .sort((a, b) => (stepOfIn(p, a) || Infinity) - (stepOfIn(p, b) || Infinity));
}
