import { useState, type FormEvent } from "react";
import { applications, date, errorMessage, proofs as api } from "../api";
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
export function ReviewButtons({
  p,
  canReview,
  admin = false,
  onAsk,
  onChange,
}: {
  p: Proof;
  canReview: boolean;
  admin?: boolean;
  onAsk: (v: ReviewVerdict) => void;
  onChange: () => void;
}) {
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
        {canReview && <ApprovePullButton p={p} admin={admin} onChange={onChange} />}
        <PullApprovalStatus p={p} />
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
export function AgentBox({ p, openComments, admin = false, onChange }: { p: Proof; openComments: number; admin?: boolean; onChange?: () => void }) {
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
            {back && <HandoffStatus p={p} replaced />}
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
            {back && prompt && openPulls(p).length > 0 ? (
              <div className="handoff-options">
                <div className="handoff-option">
                  <h4>Prompt</h4>
                  <code className="prompt-preview">{prompt}</code>
                  <div className="agent-box-actions">
                    <CopyPromptButton proofId={p.id} prompt={prompt} className="button primary">
                      Copy prompt
                    </CopyPromptButton>
                  </div>
                </div>
                <div className="handoff-option">
                  <h4>GitHub comment</h4>
                  {p.handoff?.available && p.handoff.comment ? (
                    <>
                      <CommentPreview md={p.handoff.comment} />
                      <div className="agent-box-actions">
                        <PostHandoffButton p={p} admin={admin} onChange={onChange} />
                      </div>
                    </>
                  ) : null}
                  <HandoffStatus p={p} />
                </div>
              </div>
            ) : prompt ? (
              <>
                <code className="prompt-preview">{prompt}</code>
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
        title={`Post this hand-off as a comment on ${target}, so the agent watching it picks up the review.`}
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
    return <p className="handoff-status muted small">Install the GitHub App on the repository to post this hand-off on the pull request.</p>;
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
              Prova posted it because {p.app ? <>{p.app}</> : "this application"} posts the hand-off on its own when a proof is sent back.{" "}
              {p.app && <Link to={`/apps/${encodeURIComponent(p.app)}/automation`}>Change this setting</Link>}
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

/** Set when a person ticked "Don't ask again" in the Approve PR dialog (this browser). */
const NO_ASK_APPROVE_KEY = "prova.approve.noask";
const noAskApprove = () => {
  try {
    return localStorage.getItem(NO_ASK_APPROVE_KEY) === "1";
  } catch {
    return false;
  }
};

/** Approves the open pull requests of an approved proof on GitHub, as the Prova GitHub App
 *  (ADR 0037), so the approval works on pull requests the reviewer opened. Shown when the
 *  App can approve one Prova has not approved yet. It asks first, like Post on PR: "Don't
 *  ask again" makes it automatic for the app (team admins) or stops asking in this browser.
 *  It always asks when a pull request changed after the proof. */
function ApprovePullButton({ p, admin, onChange }: { p: Proof; admin: boolean; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState(false);
  const a = p.pullRequestApproval;
  if (!a?.available) return null;
  const done = new Set(a.approved.map((x) => `${x.repository}#${x.pullRequestNumber}`));
  const pulls = openPulls(p).filter((l) => !done.has(`${l.repository}#${l.pullRequestNumber}`));
  const target = pulls.length === 1 ? `PR #${pulls[0].pullRequestNumber}` : "the pull requests";
  const approve = async () => {
    setBusy(true);
    try {
      await api.approvePullRequests({ id: p.id });
      onChange();
    } catch (e) {
      window.alert(errorMessage(e));
    }
    setBusy(false);
  };
  return (
    <>
      <button
        className="button small approve-pr"
        disabled={busy}
        onClick={() => (!a.outdated && (a.automatic || noAskApprove()) ? approve() : setAsking(true))}
        title={`Approve ${target} on GitHub as the Prova GitHub App, citing this proof.`}
      >
        <GitHubMark /> {busy ? "Approving…" : `Approve ${target}`}
      </button>
      {asking && (
        <ApprovePullDialog
          p={p}
          target={target}
          canAuto={admin && !!p.app}
          onClose={() => setAsking(false)}
          onDone={() => (setAsking(false), onChange())}
        />
      )}
    </>
  );
}

/** Confirms approving the pull requests. "Don't ask again" is saved only when the person
 *  approves: for team admins it makes the proof's app approve on its own (its Automation
 *  setting); for others it stops the dialog in this browser. */
function ApprovePullDialog({ p, target, canAuto, onClose, onDone }: { p: Proof; target: string; canAuto: boolean; onClose: () => void; onDone: () => void }) {
  const [always, setAlways] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const outdated = p.pullRequestApproval?.outdated;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.approvePullRequests({ id: p.id });
      if (always && canAuto) {
        const { application: a } = await applications.getApplication({ application: p.app });
        if (a?.automation) await applications.updateApplication({ id: a.id, automation: { ...a.automation, prApprove: true } });
      } else if (always) {
        try {
          localStorage.setItem(NO_ASK_APPROVE_KEY, "1");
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
    <Dialog title={`Approve ${target}?`} onClose={onClose}>
      <form onSubmit={submit} className="handoff-dialog">
        <p className="muted">The Prova GitHub App approves it on GitHub, with a link to this proof.</p>
        {outdated && (
          <p className="banner warn small">
            {target === "the pull requests" ? "A pull request has" : `${target} has`} changed since this proof ran
            {p.commitSha ? <> on <code>{p.commitSha.slice(0, 7)}</code></> : null}: the approval covers code the proof didn't check.
          </p>
        )}
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          {!outdated && (
            <label className="handoff-auto">
              <input type="checkbox" checked={always} onChange={(e) => setAlways(e.target.checked)} />
              <span>Don't ask again</span>
            </label>
          )}
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy}>
            {busy ? "Approving…" : `Approve ${target}`}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Where Prova approved the pull requests for this approval, linked to the review on GitHub. */
function PullApprovalStatus({ p }: { p: Proof }) {
  const list = p.pullRequestApproval?.approved ?? [];
  if (list.length === 0) return null;
  return (
    <>
      {list.map((x, i) => (
        <span key={i} className="pr-approved small" title={x.approver ? `Approved on GitHub at ${x.approver.displayName}'s request` : `Approved automatically: ${p.app || "this application"} approves pull requests when a proof is approved`}>
          <span aria-hidden>✓</span>{" "}
          <a href={x.reviewUrl} target="_blank" rel="noreferrer">
            PR #{x.pullRequestNumber} approved{x.approver ? "" : " automatically"} ↗
          </a>
        </span>
      ))}
    </>
  );
}

/** The GitHub mark, small, for buttons that act on GitHub. */
function GitHubMark() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="currentColor" aria-hidden>
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
    </svg>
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
