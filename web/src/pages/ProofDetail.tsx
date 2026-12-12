import { proofs, comments, date } from "../api";
import { useAsync } from "../useAsync";
import { ago, envLabel, isSensitive, shortSha } from "../format";
import { ErrorBox, Link, Loading, MoveIcon, RepoLinks, SensitivityBadge, StatusBadge, TrashIcon } from "../components/ui";
import { EvidenceGroup, isMedia } from "../components/Evidence";
import { ImageViewer } from "../components/ImageViewer";
import { CommentsSection, CopyPromptButton, rejectionPrompt } from "../components/Comments";
import { RejectDialog, ReviewButtons, SupersedeLinks } from "../components/ProofReview";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { EvidenceKind, type Evidence } from "../gen/prova/v1/evidence_pb";
import { ProofFolder, ProofStatus, ReviewVerdict, type Proof } from "../gen/prova/v1/proof_pb";
import { DeleteDialog, MoveDialog, PurgeDialog } from "../components/ProofActions";
import { cameFrom, navigate } from "../router";
import { useEffect, useState } from "react";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

export function ProofDetail({ id, me }: { id: string; me: GetMeResponse }) {
  const res = useAsync(() => proofs.getProof({ id }), [id]);
  const [action, setAction] = useState<"" | "move" | "delete" | "purge" | "reject">("");
  const [shot, setShot] = useState(-1);
  const [focus, setFocus] = useState<string | undefined>();
  const thread = useAsync(() => comments.listComments({ proofId: id }), [id]);
  const threads = thread.data?.comments ?? [];
  // Opening a proof marks it viewed for this person; "Mark as new" undoes it.
  const person = me.kind === "user" || me.kind === "operator";
  const loaded = res.data?.proof;
  useEffect(() => {
    if (person && loaded && !loaded.viewed) proofs.setProofsViewed({ ids: [loaded.id], viewed: true }).catch(() => {});
  }, [person, loaded]);
  // Where the proof is listed: its application's page, or All proofs.
  const home = loaded?.app ? `/apps/${encodeURIComponent(loaded.app)}` : "/proofs";
  // The list the person opened the proof from (with its view and filters), else home.
  const back = () => navigate(cameFrom() ?? home);
  const markNew = async () => {
    await proofs.setProofsViewed({ ids: [id], viewed: false });
    back();
  };
  const restore = async () => {
    await proofs.restoreProof({ id });
    res.reload();
  };
  if (res.error) return <ErrorBox error={res.error} retry={res.reload} />;
  if (!res.data?.proof) return <Loading />;
  const p = res.data.proof;
  const trashed = p.folder === ProofFolder.DELETED;
  const general = p.evidence.filter((e) => e.step === 0 || e.step > p.steps.length);
  const env = p.environment;
  const stepOf = (e: Evidence) => (e.step >= 1 && e.step <= p.steps.length ? e.step : 0);
  // Every screenshot in page order, for the lightbox's previous / next.
  const shots = [...p.evidence]
    .filter((e) => e.kind === EvidenceKind.SCREENSHOT && isMedia(e))
    .sort((a, b) => (stepOf(a) || Infinity) - (stepOf(b) || Infinity));
  const open = (e: Evidence) => (setFocus(undefined), setShot(shots.findIndex((s) => s.id === e.id)));
  // Opens the viewer on a comment's screenshot, zoomed to its pin.
  const openPin = (t: Comment) => {
    const i = shots.findIndex((s) => s.id === t.evidenceId);
    if (i < 0) return;
    setFocus(t.id);
    setShot(i);
  };
  const openCount = thread.data?.openCount ?? p.openCommentCount;
  const rejected = p.review?.verdict === ReviewVerdict.REJECTED;
  const handOff = rejected && !p.supersededBy.length ? rejectionPrompt(p.id, p.review?.note ?? "", openCount) : undefined;
  const bar = (where: "top" | "bottom") => (
    <ActionBar
      where={where}
      p={p}
      person={person}
      trashed={trashed}
      prompt={handOff}
      onAction={setAction}
      onMarkNew={markNew}
      onRestore={restore}
      onReview={res.reload}
    />
  );
  const jump = (n: number) => (ev: React.MouseEvent) => {
    ev.preventDefault();
    document.getElementById(`step-${n}`)?.scrollIntoView({ behavior: "smooth", block: "start" });
  };

  return (
    <article className="proof">
      <div className="crumbs proof-crumbs">
        {p.app ? <Link to="/">Applications</Link> : <Link to="/proofs">All proofs</Link>}
        <span aria-hidden>/</span>
        <RepoLinks links={p.links} app={p.app} prTitles />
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
        {action === "reject" && <RejectDialog p={p} openComments={openCount} onClose={() => setAction("")} onDone={() => (setAction(""), res.reload())} />}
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
          {openCount > 0 && (
            <a className="pill comments-pill" href="#comments">
              {openCount} open comment{openCount === 1 ? "" : "s"}
            </a>
          )}
          <span className="muted">
            by {p.author?.displayName} · {ago(date(p.updateTime))}
          </span>
        </div>
        {bar("top")}
        <SupersedeLinks p={p} />
        {rejected && (
          <div className="banner reject-banner" role="status">
            <div>
              <strong>Rejected by {p.review?.reviewer?.displayName || "a reviewer"}</strong>
              <span className="muted"> · {ago(date(p.review?.reviewTime))}</span>
              {p.review?.note && <p className="pre reject-note">{p.review.note}</p>}
              {handOff && (
                <p className="muted small">
                  This proof stays as it is. Hand the rejection to your coding agent: it reads the note{openCount > 0 && " and the comments"}, fixes the change and publishes a new proof that
                  replaces this one.
                </p>
              )}
            </div>
            {handOff && (
              <CopyPromptButton proofId={p.id} prompt={handOff} className="button primary small">
                Copy prompt for your agent
              </CopyPromptButton>
            )}
          </div>
        )}
      </header>

      {isSensitive(p.sensitivity) && p.evidence.length > 0 && (
        <div className="banner warn">Some evidence is not flagged as synthetic data and may contain real user or customer data. Handle it accordingly.</div>
      )}

      {p.summary && <p className="summary">{p.summary}</p>}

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
      <CommentsSection proofId={p.id} prompt={handOff} threads={threads} evidence={p.evidence} stepOf={stepOf} onChange={thread.reload} onOpenPin={openPin} />
      {bar("bottom")}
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
        />
      )}
    </article>
  );
}

/** The proof's actions, at the top of the page and again at the end, where a reviewer
 * finishes reading: Approve and Reject on the left; the agent prompt, Mark as new, Move and
 * Delete (Restore and Delete forever in the trash) on the right. */
function ActionBar({
  where,
  p,
  person,
  trashed,
  prompt,
  onAction,
  onMarkNew,
  onRestore,
  onReview,
}: {
  where: "top" | "bottom";
  p: Proof;
  person: boolean;
  trashed: boolean;
  prompt?: string;
  onAction: (a: "move" | "delete" | "purge" | "reject") => void;
  onMarkNew: () => void;
  onRestore: () => void;
  onReview: () => void;
}) {
  return (
    <div className={`action-bar ${where}`} role="toolbar" aria-label={where === "top" ? "Proof actions" : "Proof actions (end of proof)"}>
      {!trashed ? <ReviewButtons p={p} canReview={person} onReject={() => onAction("reject")} onChange={onReview} /> : <div />}
      <div className="action-bar-right">
        {!trashed && <CopyPromptButton proofId={p.id} prompt={prompt} />}
        {person && !trashed && (
          <button className="button small" onClick={onMarkNew} title="Show it as new in the inbox again">
            Mark as new
          </button>
        )}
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
