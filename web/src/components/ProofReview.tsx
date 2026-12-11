import { useState, type FormEvent } from "react";
import { date, errorMessage, proofs as api } from "../api";
import { ago } from "../format";
import { ProofFolder, ReviewVerdict, type Proof, type ProofRef } from "../gen/prova/v1/proof_pb";
import { Dialog, Link, StatusBadge } from "./ui";

// Reviews (ADR 0024): a person approves or rejects a proof. A reviewed proof no longer
// changes; the agent answers a rejection with a new proof that supersedes it.

/** Approved or Rejected, for lists and the proof page; nothing when not reviewed. */
export function ReviewBadge({ verdict, by }: { verdict?: ReviewVerdict; by?: string }) {
  if (verdict === ReviewVerdict.APPROVED)
    return (
      <span className="badge review-approved" title={by ? `Approved by ${by}` : "Approved"}>
        <span aria-hidden>✓</span> approved
      </span>
    );
  if (verdict === ReviewVerdict.REJECTED)
    return (
      <span className="badge review-rejected" title={by ? `Rejected by ${by}` : "Rejected"}>
        <span aria-hidden>✕</span> rejected
      </span>
    );
  return null;
}

/** Approve and Reject, or the review with Undo once given. */
export function ReviewButtons({ p, canReview, onReject, onChange }: { p: Proof; canReview: boolean; onReject: () => void; onChange: (p: Proof) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const review = async (verdict: ReviewVerdict) => {
    setBusy(true);
    setError("");
    try {
      const res = await api.reviewProof({ id: p.id, verdict });
      if (res.proof) onChange(res.proof);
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
      <button className="button small reject" disabled={busy} onClick={onReject}>
        <span aria-hidden>✕</span> Reject…
      </button>
      {error && <span className="error-text small">{error}</span>}
    </div>
  );
}

/** Asks what should change, then rejects the proof. */
export function RejectDialog({ p, openComments, onClose, onDone }: { p: Proof; openComments: number; onClose: () => void; onDone: (p: Proof) => void }) {
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const res = await api.reviewProof({ id: p.id, verdict: ReviewVerdict.REJECTED, note: note.trim() });
      if (res.proof) onDone(res.proof);
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };
  return (
    <Dialog title="Reject this proof?" onClose={onClose}>
      <form onSubmit={submit}>
        <p className="muted">
          The proof stays as it is. Your coding agent reads the note{openComments > 0 && <> and the {openComments} open comment{openComments === 1 ? "" : "s"}</>} through Prova, fixes the
          change and publishes a new proof that replaces this one.
        </p>
        <label className="field">
          <span>What should change? (optional)</span>
          <textarea value={note} onChange={(e) => setNote(e.target.value)} rows={4} maxLength={4000} placeholder="The confirmation shows before the save finishes." autoFocus />
        </label>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button danger" disabled={busy}>
            {busy ? "Rejecting…" : "Reject"}
          </button>
        </div>
      </form>
    </Dialog>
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
