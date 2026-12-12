import { useState, type FormEvent } from "react";
import { date, errorMessage, proofs as api } from "../api";
import { ago } from "../format";
import { ProofFolder, ReviewVerdict, type Proof, type ProofRef } from "../gen/prova/v1/proof_pb";
import { agentPrompt, CopyPromptButton, reviewPrompt } from "./Comments";
import { Dialog, Link, StatusBadge } from "./ui";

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
export function ReviewButtons({ p, canReview, onAsk, onChange }: { p: Proof; canReview: boolean; onAsk: (v: ReviewVerdict) => void; onChange: () => void }) {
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
  return (
    <div className="review-buttons">
      <button className="button small approve" disabled={busy} onClick={() => review(ReviewVerdict.APPROVED)}>
        <span aria-hidden>✓</span> Approve
      </button>
      <button className="button small changes" disabled={busy} onClick={() => onAsk(ReviewVerdict.CHANGES_REQUESTED)}>
        <span aria-hidden>±</span> Request changes…
      </button>
      <button className="button small reject" disabled={busy} onClick={() => onAsk(ReviewVerdict.REJECTED)}>
        <span aria-hidden>✕</span> Reject…
      </button>
      {error && <span className="error-text small">{error}</span>}
    </div>
  );
}

/** Asks what should change, then requests changes or rejects the proof. */
export function ReviewDialog({ p, verdict, onClose, onDone }: { p: Proof; verdict: ReviewVerdict; onClose: () => void; onDone: () => void }) {
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const reject = verdict === ReviewVerdict.REJECTED;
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
      <form onSubmit={submit}>
        <p className="muted">
          {reject
            ? "Reject when the proof does not show the change works: the wrong scenario, or evidence that is missing or unconvincing."
            : "Request changes when the change itself needs work."}{" "}
          The proof stays as it is; your coding agent reads the note and the comments, then publishes a new proof that replaces this one.
        </p>
        <label className="field">
          <span>{reject ? "Why doesn't it prove the change? (optional)" : "What should change? (optional)"}</span>
          <textarea
            value={note}
            onChange={(e) => setNote(e.target.value)}
            rows={4}
            maxLength={4000}
            placeholder={reject ? "The screenshots show the old checkout, not the new one." : "Lower-case codes (save10) should work too."}
            autoFocus
          />
        </label>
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
      <span className="muted"> · {ago(date(r.reviewTime))}</span>
      {r.note && <p className="pre review-note">{r.note}</p>}
    </div>
  );
}

/** What the prompt for the coding agent carries (the review, the open comments, what to do
 *  next), with the prompt itself and a button to copy it. */
export function AgentBox({ p, openComments }: { p: Proof; openComments: number }) {
  const r = p.review;
  const back = sentBack(p);
  const replaced = p.supersededBy.length > 0;
  const by = r?.reviewer?.displayName || "a reviewer";
  const items: { icon: string; cls?: string; text: React.ReactNode }[] = [];
  if (r?.verdict === ReviewVerdict.CHANGES_REQUESTED) items.push({ icon: "±", cls: "review-changes", text: <>Changes requested by {by}{r.note && <>: “{r.note}”</>}</> });
  else if (r?.verdict === ReviewVerdict.REJECTED) items.push({ icon: "✕", cls: "review-rejected", text: <>Rejected by {by}{r.note && <>: “{r.note}”</>}</> });
  else if (r?.verdict === ReviewVerdict.APPROVED) items.push({ icon: "✓", cls: "review-approved", text: <>Approved by {by}: nothing to change</> });
  else items.push({ icon: "○", text: "Not reviewed yet" });
  items.push(
    openComments > 0
      ? { icon: String(openComments), cls: "count", text: `${openComments} open comment${openComments === 1 ? "" : "s"} to address and reply to` }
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
          <p className="muted small">A newer proof replaces this one, so hand off from there.</p>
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
            {prompt ? (
              <code className="prompt-preview">{prompt}</code>
            ) : (
              <p className="muted small">Nothing for your agent yet. Request changes, reject the proof or comment on it, then copy the prompt.</p>
            )}
          </>
        )}
      </div>
      {prompt && !replaced && (
        <CopyPromptButton proofId={p.id} prompt={prompt} className="button primary">
          Copy prompt
        </CopyPromptButton>
      )}
    </section>
  );
}

/** Close (move to Closed, separate from review) or Reopen a proof a person closed. */
export function CloseButton({ p, onChange }: { p: Proof; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const closed = !!p.closeTime;
  const toggle = async () => {
    setBusy(true);
    try {
      await api.closeProof({ id: p.id, reopen: closed });
      onChange();
    } catch (e) {
      window.alert(errorMessage(e));
    }
    setBusy(false);
  };
  if (closed)
    return (
      <button className="button small" disabled={busy} onClick={toggle} title="Reopen: back to the inbox">
        Reopen
      </button>
    );
  return (
    <button className="button small icon-only" disabled={busy} onClick={toggle} title="Close: move it to Closed, whatever its review" aria-label="Close proof">
      <CloseIcon />
    </button>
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
export function SupersedeLinks({ p }: { p: Proof }) {
  if (!p.supersedes && p.supersededBy.length === 0) return null;
  const latest = p.supersededBy[p.supersededBy.length - 1];
  return (
    <div className="supersede">
      {latest && (
        <div className="banner info supersede-row">
          <strong>A newer proof replaces this one:</strong> <RefLink r={latest} />
          {p.supersededBy.length > 1 && <span className="muted small"> (and {p.supersededBy.length - 1} more)</span>}
        </div>
      )}
      {p.supersedes && (
        <div className="supersede-row muted">
          Replaces an earlier proof: <RefLink r={p.supersedes} />
        </div>
      )}
    </div>
  );
}
