import { proofs, comments, date } from "../api";
import { useAsync } from "../useAsync";
import { keepEvidenceUrls } from "../stableUrls";
import { ago, envLabel, isSensitive, shortSha } from "../format";
import { Link, Loading, MoveIcon, RepoLinks, SensitivityBadge, StatusBadge, TrashIcon } from "../components/ui";
import { EvidenceGroup, isMedia } from "../components/Evidence";
import { ImageViewer } from "../components/ImageViewer";
import { VideoViewer } from "../components/VideoViewer";
import { CommentsSection } from "../components/Comments";
import { ProofLanes } from "../components/ReviewLanes";
import { LaneNames } from "../components/LanePill";
import { AgentBox, CloseButton, ReviewBanner, ReviewButtons, ReviewDialog, SupersedeLinks } from "../components/ProofReview";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { EvidenceKind, type Evidence } from "../gen/prova/v1/evidence_pb";
import { ProofFolder, ProofStatus, ReviewVerdict, type Proof } from "../gen/prova/v1/proof_pb";
import { DeleteDialog, MoveDialog, PurgeDialog } from "../components/ProofActions";
import { cameFrom, navigate, useLocation } from "../router";
import { useEffect, useRef, useState } from "react";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import { MissingProof, ProofInBox } from "../components/Quantum";
import { Markdown } from "../components/Markdown";

export function ProofDetail({ id, me }: { id: string; me: GetMeResponse }) {
  // Live reloads keep the evidence links already on screen, so images don't load again.
  const res = useAsync(() => proofs.getProof({ id }).then((r) => (keepEvidenceUrls(r.proof?.evidence), r)), [id], ["proofs", "pulls"]);
  const [action, setAction] = useState<"" | "move" | "delete" | "purge">("");
  const [asking, setAsking] = useState<ReviewVerdict>(ReviewVerdict.UNSPECIFIED);
  const [shot, setShot] = useState(-1);
  // The video open in the video viewer, and where it starts (seconds).
  const [clip, setClip] = useState<{ i: number; at?: number }>({ i: -1 });
  const [focus, setFocus] = useState<string | undefined>();
  // A proof in the trash opened from a link (a pull request, a new tab) shows the box first;
  // opened from a list in the app, it shows the proof.
  const [peek, setPeek] = useState(() => cameFrom() !== undefined);
  const thread = useAsync(() => comments.listComments({ proofId: id }), [id], ["comments"]);
  const threads = thread.data?.comments ?? [];
  // Opening a proof marks it viewed for this person.
  const person = me.kind === "user" || me.kind === "operator";
  const admin = me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const loaded = res.data?.proof;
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
    requestAnimationFrame(() => {
      const el = document.getElementById(`comment-${linked}`) ?? document.getElementById(`comment-${t.id}`);
      el?.scrollIntoView({ behavior: "smooth", block: "center" });
      el?.classList.add("linked");
    });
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
  const env = p.environment;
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
      person={person}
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

  return (
    <article className="proof">
      <div className="crumbs proof-crumbs">
        {p.app ? <Link to={home}>{p.app}</Link> : <Link to="/proofs">All proofs</Link>}
        <span aria-hidden>/</span>
        <RepoLinks links={p.links} prTitles />
      </div>
      <header className="proof-head">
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
          <ReviewDialog p={p} verdict={asking} onClose={() => setAsking(ReviewVerdict.UNSPECIFIED)} onDone={() => (setAsking(ReviewVerdict.UNSPECIFIED), res.reload())} />
        )}
        <div className="meta">
          <StatusBadge status={p.status} />
          <SensitivityBadge sensitivity={p.sensitivity} />
          {env && env.kind !== 0 && (
            <span className="pill">
              {envLabel[env.kind]}
              {env.label && ` · ${env.label}`}
            </span>
          )}
          {env?.url && (
            <a href={env.url} target="_blank" rel="noreferrer">
              {env.url} ↗
            </a>
          )}
          {p.commitSha && <code>{shortSha(p.commitSha)}</code>}
          {p.closeTime && (
            <span className="badge closed-badge" title={`Closed by ${p.closedBy?.displayName ?? "someone"} ${ago(date(p.closeTime))}`}>
              closed by {p.closedBy?.displayName || "someone"}
            </span>
          )}
          {p.round > 1 && (
            <span className="pill" title="How many times this change has been proven: one more than the proof it replaces">
              Round {p.round}
            </span>
          )}
          {openCount > 0 && (
            <a className="pill comments-pill" href="#comments">
              {openCount} open comment{openCount === 1 ? "" : "s"}
            </a>
          )}
          {p.openBlockerCount > 0 && (
            <a className="pill blocker-pill" href="#comments" title="Open comments marked blocker: the proof cannot be approved until they are resolved">
              {p.openBlockerCount} blocker{p.openBlockerCount === 1 ? "" : "s"}
            </a>
          )}
          <span className="muted">
            by {p.author?.displayName} · {ago(date(p.updateTime))}
          </span>
        </div>
        {bar("top")}
        <SupersedeLinks p={p} />
        <ReviewBanner p={p} />
        <ProofLanes p={p} canReview={person && !trashed} onChange={res.reload} />
        {!trashed && <AgentBox p={p} openComments={openCount} admin={admin} onChange={res.reload} />}
      </header>

      {isSensitive(p.sensitivity) && p.evidence.length > 0 && (
        <div className="banner warn">Some evidence is not flagged as synthetic data and may contain real user or customer data. Handle it accordingly.</div>
      )}

      {p.summary && <Markdown className="summary" text={p.summary} />}

      <section className="grid2">
        {p.preconditions && (
          <div className="card">
            <h3>Preconditions</h3>
            <p className="pre">{p.preconditions}</p>
          </div>
        )}
        {(p.expectedResult || p.actualResult) && (
          <div className="card">
            <h3>Expected</h3>
            <p className="pre">{p.expectedResult || "—"}</p>
            <h3>Actual</h3>
            <p className={`pre ${p.status === ProofStatus.FAILED ? "bad" : ""}`}>{p.actualResult || "—"}</p>
          </div>
        )}
      </section>

      {p.steps.length > 0 && (
        <section className="steps-section">
          <div className="steps-title">
            <h2>Steps</h2>
            <span className="muted">{p.steps.length}</span>
          </div>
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
          <h2>{p.steps.length ? "More evidence" : "Evidence"}</h2>
          <EvidenceGroup items={general} onOpen={open} threads={threads} onOpenPin={openPin} />
        </section>
      )}
      {p.evidence.length === 0 && <p className="muted">No evidence attached yet.</p>}
      <LaneNames.Provider value={Object.fromEntries(p.lanes.map((l) => [l.laneId, l.name]))}>
        <CommentsSection proofId={p.id} threads={threads} evidence={p.evidence} stepOf={stepOf} onChange={thread.reload} onOpenPin={openPin} />
      </LaneNames.Provider>
      {bar("bottom")}
      {/* Once the proof is reviewed, its outcome and the hand-off to the agent repeat under
          the bottom action bar, so a review given there shows its outcome where it was given. */}
      {p.review && !trashed && (
        <section className="end-status" aria-label="Review outcome">
          {p.links.some((l) => l.pullRequestNumber > 0) && (
            <div className="end-pr">
              <span className="muted small">Pull request</span>
              <RepoLinks links={p.links} prTitles />
            </div>
          )}
          <ReviewBanner p={p} />
          <AgentBox p={p} openComments={openCount} admin={admin} onChange={res.reload} />
        </section>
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

/** The proof's actions, at the top of the page and again at the end, where a reviewer
 * finishes reading. The review on the left (Approve, Request changes, Reject); Close or
 * Reopen, Move and Delete on the right (Restore and Delete forever in the trash). */
function ActionBar({
  where,
  p,
  person,
  trashed,
  onAction,
  onAsk,
  onRestore,
  onChange,
}: {
  where: "top" | "bottom";
  p: Proof;
  person: boolean;
  trashed: boolean;
  onAction: (a: "move" | "delete" | "purge") => void;
  onAsk: (v: ReviewVerdict) => void;
  onRestore: () => void;
  onChange: () => void;
}) {
  return (
    <div className={`action-bar ${where}`} role="toolbar" aria-label={where === "top" ? "Proof actions" : "Proof actions (end of proof)"}>
      {!trashed ? <ReviewButtons p={p} canReview={person} onAsk={onAsk} onChange={onChange} /> : <div />}
      <div className="action-bar-right">
        {person && !trashed && <CloseButton p={p} onChange={onChange} />}
        <button className="button small icon-only" onClick={() => onAction("move")} title={p.app ? "Move to another app" : "Add to an app"} aria-label={p.app ? "Move to app…" : "Add to app…"}>
          <MoveIcon />
        </button>
        {p.canDelete && !trashed && (
          <button className="button small icon-only" onClick={() => onAction("delete")} title="Delete" aria-label="Delete…">
            <TrashIcon />
          </button>
        )}
        {p.canDelete && trashed && (
          <>
            <button className="button small" onClick={onRestore}>
              Restore
            </button>
            <button className="button small" onClick={() => onAction("purge")}>
              Delete forever…
            </button>
          </>
        )}
      </div>
    </div>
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
