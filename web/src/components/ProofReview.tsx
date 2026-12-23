import { useState, type FormEvent } from "react";
import { applications, date, errorMessage, proofs as api } from "../api";
import { ago } from "../format";
import { AuthorKind, ProofFolder, ReviewVerdict, type Proof, type ProofRef } from "../gen/prova/v1/proof_pb";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { agentPrompt, CopyPromptButton, reviewPrompt } from "./Comments";
import { Dialog, Link, StatusBadge } from "./ui";
import { nameList, waitingNames } from "../people";

// Reviews (ADR 0024), as on a pull request: a person approves a proof, requests changes or
// rejects it. A reviewed proof no longer changes; the agent answers with a new proof that
// supersedes it. Closing a proof is separate from review.

const verdicts = {
  [ReviewVerdict.APPROVED]: { cls: "review-approved", icon: "✓", label: "approved", done: "Approved" },
  [ReviewVerdict.CHANGES_REQUESTED]: { cls: "review-changes", icon: "±", label: "changes requested", done: "Changes requested" },
  [ReviewVerdict.REJECTED]: { cls: "review-rejected", icon: "✕", label: "rejected", done: "Rejected" },
} as Record<number, { cls: string; icon: string; label: string; done: string }>;

/** The review verdict as a badge, for lists and the proof page; nothing when not reviewed. */
export function ReviewBadge({ verdict, by }: { verdict?: ReviewVerdict; by?: string }) {
  const v = verdict ? verdicts[verdict] : undefined;
  if (!v) return null;
  return (
    <span className={`badge ${v.cls}`} title={by ? `${v.done} by ${by}` : v.done}>
      <span aria-hidden>{v.icon}</span> {v.label}
    </span>
  );
}

/** Whether the review sends the proof back to the agent. */
export const sentBack = (p: Proof) => p.review?.verdict === ReviewVerdict.CHANGES_REQUESTED || p.review?.verdict === ReviewVerdict.REJECTED;

/** Approve, Request changes and Reject; once reviewed, the verdict with Undo. */
export function ReviewButtons({ p, meId, canReview, onAsk, onChange }: { p: Proof; meId: string; canReview: boolean; onAsk: (v: ReviewVerdict) => void; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const review = async (verdict: ReviewVerdict) => {
    setBusy(true);
    setError("");
    try {
      await api.reviewProof({ id: p.id, verdict });
      onChange();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  };
  const r = p.review;
  if (r && r.verdict !== ReviewVerdict.UNSPECIFIED) {
    return (
      <div className="review-buttons">
        <ReviewBadge verdict={r.verdict} />
        <span className="muted small">
          by {r.reviewer?.displayName || "a reviewer"} · {ago(date(r.reviewTime))}
        </span>
        {canReview && (
          <button className="link small" disabled={busy} onClick={() => review(ReviewVerdict.UNSPECIFIED)} title="Clear the review; the proof can change again">
            Undo
          </button>
        )}
        {error && <span className="error-text small">{error}</span>}
      </div>
    );
  }
  if (!canReview) return <div className="review-buttons" />;
  // Approved by this person, and still waiting for others (ADR 0056).
  const waiting = waitingNames(p);
  if (waiting.length > 0 && p.reviewers.some((x) => x.reviewer?.id === meId && x.review?.verdict === ReviewVerdict.APPROVED)) {
    return (
      <div className="review-buttons">
        <ReviewBadge verdict={ReviewVerdict.APPROVED} />
        <span className="muted small">by you · waiting for {nameList(waiting)}</span>
        <button className="link small" disabled={busy} onClick={() => review(ReviewVerdict.UNSPECIFIED)} title="Take your approval back">
          Undo
        </button>
        {error && <span className="error-text small">{error}</span>}
      </div>
    );
  }
  return (
    <div className="review-buttons">
      <button className="button small approve" disabled={busy} onClick={() => review(ReviewVerdict.APPROVED)}>
        <span aria-hidden>✓</span> Approve
      </button>
      <button className="button small changes" disabled={busy} onClick={() => onAsk(ReviewVerdict.CHANGES_REQUESTED)} aria-label="Request changes…">
        <span aria-hidden>±</span> <span className="label-long">Request changes…</span>
        <span className="label-short" aria-hidden>
          Changes…
        </span>
      </button>
      <button className="button small reject" disabled={busy} onClick={() => onAsk(ReviewVerdict.REJECTED)}>
        <span aria-hidden>✕</span> Reject…
      </button>
      {error && <span className="error-text small">{error}</span>}
    </div>
  );
}

/** Asks what should change, then requests changes or rejects the proof. */
/** Request changes or Reject. The proof's open comments go to the agent with the review, so
 * the dialog lists them; a note is optional and opens only when asked for (on a phone the
 * keyboard then comes up for it, not before). */
export function ReviewDialog({ p, verdict, threads, onClose, onDone }: { p: Proof; verdict: ReviewVerdict; threads: Comment[]; onClose: () => void; onDone: () => void }) {
  const [note, setNote] = useState("");
  const [writing, setWriting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const reject = verdict === ReviewVerdict.REJECTED;
  const open = threads.filter((t) => !t.resolved);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.reviewProof({ id: p.id, verdict, note: note.trim() });
      onDone();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };
  return (
    <Dialog title={reject ? "Reject this proof?" : "Request changes?"} onClose={onClose}>
      <form onSubmit={submit} className="review-form">
        {open.length > 0 && (
          <>
            <p className="review-sends">
              Sends {open.length === 1 ? "your comment" : `${open.length} comments`}:
            </p>
            <ol className="review-comments">
              {open.map((t) => (
                <li key={t.id}>
                  <span className="pin-badge" aria-label={`Comment ${t.number}`}>
                    {t.number}
                  </span>
                  <span className="review-comment-body">{t.body}</span>
                </li>
              ))}
            </ol>
          </>
        )}
        {writing ? (
          <textarea className="review-note" aria-label="Note" value={note} onChange={(e) => setNote(e.target.value)} rows={3} maxLength={4000} autoFocus />
        ) : (
          <button type="button" className="link review-add-note" onClick={() => setWriting(true)}>
            + Add a note
          </button>
        )}
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className={`button ${reject ? "danger" : "primary"}`} disabled={busy}>
            {busy ? "Saving…" : reject ? "Reject" : "Request changes"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** The verdict that sends a proof back, with who and the note. */
export function ReviewBanner({ p }: { p: Proof }) {
  const r = p.review;
  if (!r || !sentBack(p)) return null;
  const v = verdicts[r.verdict];
  return (
    <div className={`banner review-banner ${v.cls}`} role="status">
      <strong>
        {v.done} by {r.reviewer?.displayName || "a reviewer"}
      </strong>
      {r.reviewer?.kind === AuthorKind.AGENT && <span className="pill tiny"> reviewer agent</span>}
      <span className="muted"> · {ago(date(r.reviewTime))}</span>
      {r.note && <p className="pre review-note">{r.note}</p>}
    </div>
  );
}

/** Whether the hand-off box has anything for the coding agent: the proof was sent back
 *  (changes requested or rejected), it has open comments, or it was approved and the
 *  approval can go to (or went to) an open pull request. A proof not reviewed yet with no
 *  comments, or one approved with nowhere to post, shows no box. A proof a newer one
 *  replaces shows it only to say where the review was posted. */
export function agentBoxNeeded(p: Proof, openComments: number): boolean {
  const h = p.handoff;
  if (p.supersededBy.length > 0) return (sentBack(p) || p.review?.verdict === ReviewVerdict.APPROVED) && !!h?.posted.length;
  if (sentBack(p) || openComments > 0) return true;
  return p.review?.verdict === ReviewVerdict.APPROVED && openPulls(p).length > 0 && !!(h?.available || h?.posted.length);
}

/** What the prompt for the coding agent carries (the review, the open comments, what to do
 *  next), with the prompt itself and a button to copy it. */
export function AgentBox({ p, openComments, admin = false, canPost, onChange }: { p: Proof; openComments: number; admin?: boolean; canPost: boolean; onChange?: () => void }) {
  const r = p.review;
  const back = sentBack(p);
  const approved = r?.verdict === ReviewVerdict.APPROVED;
  const replaced = p.supersededBy.length > 0;
  const by = r?.reviewer?.displayName || "a reviewer";
  const items: { icon: string; cls?: string; text: React.ReactNode }[] = [];
  // A proof sent back shows its verdict and note in the banner just above, so the list
  // starts with what the agent has to do.
  if (back) {
    /* the review banner says it */
  } else if (r?.verdict === ReviewVerdict.CHANGES_REQUESTED) items.push({ icon: "±", cls: "review-changes", text: <>Changes requested by {by}{r.note && <>: “{r.note}”</>}</> });
  else if (r?.verdict === ReviewVerdict.REJECTED) items.push({ icon: "✕", cls: "review-rejected", text: <>Rejected by {by}{r.note && <>: “{r.note}”</>}</> });
  else if (r?.verdict === ReviewVerdict.APPROVED) items.push({ icon: "✓", cls: "review-approved", text: <>Approved by {by}: nothing to change</> });
  else items.push({ icon: "○", text: "Not reviewed yet" });
  items.push(
    openComments > 0
      ? { icon: String(openComments), cls: "count", text: `${openComments} open comment${openComments === 1 ? "" : "s"} to address` }
      : { icon: "0", cls: "count none", text: "No open comments" },
  );
  if (back) items.push({ icon: "→", text: "Publish a new proof that replaces this one" });
  const prompt = back
    ? reviewPrompt(p.id, r?.verdict === ReviewVerdict.REJECTED ? "rejected" : "changes requested", r?.note ?? "", openComments)
    : openComments > 0
      ? agentPrompt(p.id)
      : undefined;
  return (
    <section className="agent-box" aria-label="Hand off to your coding agent">
      <div className="agent-box-main">
        <h3>Hand off to your coding agent</h3>
        {replaced ? (
          <>
            <p className="muted small">A newer proof replaces this one, so hand off from there.</p>
            {(back || approved) && <HandoffStatus p={p} replaced />}
          </>
        ) : (
          <>
            <ul className="agent-items">
              {items.map((it, i) => (
                <li key={i}>
                  <span className={`agent-item-icon ${it.cls ?? ""}`} aria-hidden>
                    {it.icon}
                  </span>
                  <span>{it.text}</span>
                </li>
              ))}
            </ul>
            {(back || approved) && p.handoff && openPulls(p).length > 0 ? (
              <div className={`handoff-options${prompt ? "" : " single"}`}>
                {prompt && (
                  <div className="handoff-option">
                    <h4>Prompt</h4>
                    <PromptPreview prompt={prompt} />
                    <div className="agent-box-actions">
                      <CopyPromptButton proofId={p.id} prompt={prompt} className="button primary">
                        Copy prompt
                      </CopyPromptButton>
                    </div>
                  </div>
                )}
                <div className="handoff-option">
                  <h4>GitHub comment</h4>
                  {p.handoff?.available && p.handoff.comment ? (
                    <>
                      <CommentPreview md={p.handoff.comment} />
                      <div className="agent-box-actions">
                        {canPost && <PostHandoffButton p={p} admin={admin} onChange={onChange} />}
                      </div>
                    </>
                  ) : null}
                  <HandoffStatus p={p} />
                </div>
              </div>
            ) : prompt ? (
              <>
                <PromptPreview prompt={prompt} />
                <div className="agent-box-actions">
                  <CopyPromptButton proofId={p.id} prompt={prompt} className="button primary">
                    Copy prompt
                  </CopyPromptButton>
                </div>
              </>
            ) : (
              <p className="muted small">Nothing for your agent yet. Request changes, reject the proof or comment on it, then copy the prompt.</p>
            )}
          </>
        )}
      </div>
    </section>
  );
}

/** The prompt itself, folded away: the Copy prompt button is what most people need. */
function PromptPreview({ prompt }: { prompt: string }) {
  return (
    <details className="prompt-details">
      <summary>Show the prompt</summary>
      <code className="prompt-preview">{prompt}</code>
    </details>
  );
}

/** Inline Markdown of the hand-off comment: **bold**, [links](url) and `code`, as GitHub shows them. */
function inline(text: string): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  const re = /\*\*(.+?)\*\*|\[((?:\\.|[^\]])+)\]\(([^)\s]+)\)|`([^`]+)`/g;
  let last = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    out.push(text.slice(last, m.index));
    if (m[1] !== undefined) out.push(<strong key={m.index}>{m[1]}</strong>);
    else if (m[4] !== undefined) out.push(<code key={m.index}>{m[4]}</code>);
    else out.push(<span key={m.index} className="comment-link">{m[2].replace(/\\(.)/g, "$1")}</span>);
    last = m.index + m[0].length;
  }
  out.push(text.slice(last));
  return out;
}

/** The hand-off comment as it reads on GitHub (the few Markdown forms it uses), without the
 *  hidden marker. */
function CommentPreview({ md }: { md: string }) {
  const blocks = md
    .replace(/^<!--.*?-->\n/, "")
    .replace(/<\/?sub>/g, "")
    .trim()
    .split(/\n\n+/);
  return (
    <div className="comment-preview" aria-label="The comment Prova posts on GitHub">
      {blocks.map((b, i) =>
        b.startsWith("### ") ? (
          <h5 key={i}>{b.slice(4)}</h5>
        ) : b.startsWith("> ") ? (
          <blockquote key={i}>{inline(b.slice(2))}</blockquote>
        ) : (
          <p key={i} className={i === blocks.length - 1 ? "muted small" : undefined}>
            {inline(b)}
          </p>
        ),
      )}
    </div>
  );
}

/** The proof's pull requests a hand-off can go to: linked and not merged or closed. */
const openPulls = (p: Proof) => p.links.filter((l) => l.pullRequestNumber > 0 && l.pullRequestState !== "merged" && l.pullRequestState !== "closed");

/** Set when a person ticked "Don't ask me again" in the Post on PR dialog (this browser). */
const NO_ASK_KEY = "prova.handoff.noask";
const noAsk = () => {
  try {
    return localStorage.getItem(NO_ASK_KEY) === "1";
  } catch {
    return false;
  }
};

/** Posts the hand-off as a comment on the proof's open pull requests, so an agent watching
 *  them picks up the review (ADR 0031). Shown when the GitHub App can post there. It asks
 *  first, in a dialog that can make posting automatic for the app (team admins) or stop
 *  asking in this browser; once posting is automatic it posts straight away. */
function PostHandoffButton({ p, admin, onChange }: { p: Proof; admin: boolean; onChange?: () => void }) {
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState(false);
  const h = p.handoff;
  if (!h?.available) return null;
  const pulls = openPulls(p);
  const target = pulls.length === 1 ? `PR #${pulls[0].pullRequestNumber}` : "the pull requests";
  const post = async () => {
    setBusy(true);
    try {
      await api.postHandoff({ id: p.id });
      onChange?.();
    } catch (e) {
      window.alert(errorMessage(e));
    }
    setBusy(false);
  };
  const again = h.posted.length > 0;
  return (
    <>
      <button
        className="button"
        disabled={busy}
        onClick={() => (h.automatic || noAsk() ? post() : setAsking(true))}
        title={`Post this as a comment on ${target}, so the agent watching it picks up the review.`}
      >
        {busy ? "Posting…" : again ? `Post again on ${target}` : `Post on ${target}`}
      </button>
      {asking && <PostHandoffDialog p={p} target={target} canAuto={admin && !!p.app} onClose={() => setAsking(false)} onDone={() => (setAsking(false), onChange?.())} />}
    </>
  );
}

/** Confirms posting the hand-off. "Don't ask again" is saved only when the person posts:
 *  Cancel or the close button keep asking next time. For team admins it makes posting
 *  automatic for the proof's app (the app's Automation setting); for others it stops the
 *  dialog in this browser. */
function PostHandoffDialog({ p, target, canAuto, onClose, onDone }: { p: Proof; target: string; canAuto: boolean; onClose: () => void; onDone: () => void }) {
  const [always, setAlways] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.postHandoff({ id: p.id });
      if (always && canAuto) {
        const { application: a } = await applications.getApplication({ application: p.app });
        if (a?.automation) await applications.updateApplication({ id: a.id, automation: { ...a.automation, prHandoff: true } });
      } else if (always) {
        try {
          localStorage.setItem(NO_ASK_KEY, "1");
        } catch {
          /* private mode: it asks again next time */
        }
      }
      onDone();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };
  return (
    <Dialog title={`Post on ${target}?`} onClose={onClose}>
      <form onSubmit={submit} className="handoff-dialog">
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <label className="handoff-auto">
            <input type="checkbox" checked={always} onChange={(e) => setAlways(e.target.checked)} />
            <span>Don't ask again</span>
          </label>
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy}>
            {busy ? "Posting…" : `Post on ${target}`}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Where the hand-off was posted for this review, and whether Prova posts it on its own. */
function HandoffStatus({ p, replaced = false }: { p: Proof; replaced?: boolean }) {
  const h = p.handoff;
  const hasPull = openPulls(p).length > 0;
  if (replaced && !h?.posted.length) return null;
  if (!h || (!h.available && h.posted.length === 0)) {
    if (!hasPull) return null;
    return <p className="handoff-status muted small">Install the GitHub App on the repository to post the review on the pull request.</p>;
  }
  if (h.posted.length === 0) return null;
  return (
    <div className="handoff-status small">
      {h.posted.map((x, i) => (
        <div key={i} className="handoff-posted">
          <span aria-hidden>✓</span> {x.poster ? "Posted on" : "Posted automatically on"}{" "}
          <a href={x.commentUrl} target="_blank" rel="noreferrer">
            {x.repository}#{x.pullRequestNumber} ↗
          </a>{" "}
          <span className="muted">
            {x.poster ? `by ${x.poster.displayName} · ` : ""}
            {ago(date(x.postTime))}
          </span>
          {!x.poster && (
            <div className="muted handoff-why">
              Prova posted it because {p.app ? <>{p.app}</> : "this application"} posts the review on its own when a proof is reviewed.{" "}
              {p.app && <Link to={`/apps/${encodeURIComponent(p.app)}/automation`}>Change this setting</Link>}
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

function RefLink({ r }: { r: ProofRef }) {
  return (
    <span className="ref-link">
      <Link to={`/proofs/${r.id}`}>{r.title}</Link> <StatusBadge status={r.status} /> <ReviewBadge verdict={r.review} />
      {r.folder === ProofFolder.DELETED && <span className="muted small">deleted</span>}
      {r.createTime && <span className="muted small">{ago(date(r.createTime))}</span>}
    </span>
  );
}

/** The earlier proof this one replaces, and the later proofs that replace it. */
export function SupersedeLinks({ p, newer = true, earlier = true }: { p: Proof; newer?: boolean; earlier?: boolean }) {
  const before = earlier ? p.supersedes : undefined;
  return (
    <>
      {newer && <ReplacedBanner p={p} />}
      {before && (
        <div className="supersede-row muted">
          {newer ? "Replaces an earlier proof: " : ""}
          <RefLink r={before} />
        </div>
      )}
    </>
  );
}

/** The newest proof that replaces this one (the last of supersededBy). */
export const replacement = (p: Proof): ProofRef | undefined => p.supersededBy[p.supersededBy.length - 1];

/** On a proof a newer proof replaces: says so first, before anything asks for a review, and
 *  takes the reader to the newer proof in one click. The old proof stays for the record. */
export function ReplacedBanner({ p }: { p: Proof }) {
  const latest = replacement(p);
  if (!latest) return null;
  const others = p.supersededBy.length - 1;
  return (
    <section className="replaced-banner" role="status" aria-label="Replaced by a newer proof">
      <div className="replaced-main">
        <strong className="replaced-title">
          <ReplacedIcon /> Replaced by a newer proof
        </strong>
        <p className="replaced-text">
          This proof is kept for the record. Review the newer one instead
          {others > 0 && <> ({others} other {others === 1 ? "proof also replaces" : "proofs also replace"} it)</>}.
        </p>
        <div className="replaced-ref">
          <RefLink r={latest} />
        </div>
      </div>
      <Link to={`/proofs/${latest.id}`} className="button primary replaced-go">
        Open newer proof <span aria-hidden>→</span>
      </Link>
    </section>
  );
}

/** Two arrows chasing each other: one version handing over to the next. */
export function ReplacedIcon() {
  return (
    <svg className="replaced-icon" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M2.5 5.5h9l-2.5-2.5M13.5 10.5h-9l2.5 2.5" />
    </svg>
  );
}
