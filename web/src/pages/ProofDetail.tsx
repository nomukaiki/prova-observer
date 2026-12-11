import { proofs, comments, date } from "../api";
import { useAsync } from "../useAsync";
import { ago, envLabel, isSensitive, shortSha } from "../format";
import { ErrorBox, Link, Loading, RepoLinks, SensitivityBadge, StatusBadge } from "../components/ui";
import { EvidenceGroup, isMedia } from "../components/Evidence";
import { ImageViewer } from "../components/ImageViewer";
import { CommentsSection, CopyPromptButton } from "../components/Comments";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { EvidenceKind, type Evidence } from "../gen/prova/v1/evidence_pb";
import { ProofStatus } from "../gen/prova/v1/proof_pb";
import { DeleteDialog, MoveDialog } from "../components/ProofActions";
import { navigate } from "../router";
import { useEffect, useState } from "react";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

export function ProofDetail({ id, me }: { id: string; me: GetMeResponse }) {
  const res = useAsync(() => proofs.getProof({ id }), [id]);
  const [action, setAction] = useState<"" | "move" | "delete">("");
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
  const markNew = async () => {
    await proofs.setProofsViewed({ ids: [id], viewed: false });
    navigate("/");
  };
  if (res.error) return <ErrorBox error={res.error} retry={res.reload} />;
  if (!res.data?.proof) return <Loading />;
  const p = res.data.proof;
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
  const jump = (n: number) => (ev: React.MouseEvent) => {
    ev.preventDefault();
    document.getElementById(`step-${n}`)?.scrollIntoView({ behavior: "smooth", block: "start" });
  };

  return (
    <article className="proof">
      <div className="crumbs proof-crumbs">
        <Link to="/">Proofs</Link>
        <span aria-hidden>/</span>
        <RepoLinks links={p.links} app={p.app} prTitles />
      </div>
      <header className="proof-head">
        <div className="title-row">
          <h1>{p.title}</h1>
          <div className="title-actions">
            <CopyPromptButton proofId={p.id} />
            {person && (
              <button className="button small" onClick={markNew} title="Show it as new in the inbox again">
                Mark as new
              </button>
            )}
            <button className="button small" onClick={() => setAction("move")}>
              {p.app ? "Move to app…" : "Add to app…"}
            </button>
            {p.canDelete && (
              <button className="button small" onClick={() => setAction("delete")}>
                Delete…
              </button>
            )}
          </div>
        </div>
        {action === "move" && <MoveDialog proofs={[p]} onClose={() => setAction("")} onDone={() => (setAction(""), res.reload())} />}
        {action === "delete" && <DeleteDialog proofs={[p]} onClose={() => setAction("")} onDone={() => navigate("/")} />}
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
      <CommentsSection proofId={p.id} threads={threads} evidence={p.evidence} stepOf={stepOf} onChange={thread.reload} onOpenPin={openPin} />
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
