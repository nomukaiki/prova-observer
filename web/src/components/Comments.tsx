import { useEffect, useRef, useState, type ReactNode } from "react";
import { comments as api, date, errorMessage } from "../api";
import { ago, rangeLabel } from "../format";
import { categoryLabels, severityLabels } from "../roles";
import { LanePill } from "./LanePill";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { EvidenceKind, type Evidence } from "../gen/prova/v1/evidence_pb";
import { AuthorKind } from "../gen/prova/v1/proof_pb";
import { copyText } from "../clipboard";
import { Dialog } from "./ui";

/** The prompt a person pastes into their coding agent to address a proof's comments. */
export function agentPrompt(proofId: string): string {
  return `Use Prova to read the review comments on proof ${proofId}, make the changes they ask for, and resolve each comment you addressed. Reply to a comment only if you disagree or can't do what it asks.`;
}

/** The prompt a person pastes into their coding agent to answer a proof sent back with
 *  changes requested or rejected: read the note and the comments, fix it, and prove it again
 *  with a proof that replaces it. */
export function reviewPrompt(proofId: string, verdict: "changes requested" | "rejected", note: string, openComments: number): string {
  const n = note.trim();
  const why = n ? ` The reviewer wrote: "${n}"${/[.!?]$/.test(n) ? "" : "."}` : "";
  const notes = openComments > 0 ? ` and the ${openComments} open review comment${openComments === 1 ? "" : "s"} (list_comments)` : "";
  const reply = openComments > 0 ? ". Resolve the comments you addressed; reply to one only if you disagree or can't do what it asks" : "";
  const what = verdict === "rejected" ? "was rejected in Prova: it does not show the change works." : "was sent back in Prova with changes requested.";
  return (
    `Proof ${proofId} ${what}${why} Use Prova to read the review (get_proof)${notes}, make the changes, ` +
    `then prove it again with a new proof that supersedes it (create_proof with supersedes "${proofId}")${reply}.`
  );
}

/** Copies the agent prompt; shows "Copied" for a moment. */
export function CopyPromptButton({ proofId, prompt, className = "button small", children }: { proofId: string; prompt?: string; className?: string; children?: ReactNode }) {
  const [copied, setCopied] = useState(false);
  const [manual, setManual] = useState(false);
  const text = prompt ?? agentPrompt(proofId);
  const copy = async () => {
    if (await copyText(text)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } else setManual(true);
  };
  return (
    <>
      <button type="button" className={className} onClick={copy} title={text}>
        {copied ? "Copied" : (children ?? "Copy prompt for your agent")}
      </button>
      {manual && <CopyByHandDialog text={text} onClose={() => setManual(false)} />}
    </>
  );
}

/** When the browser won't let Prova copy: the prompt, selected, to copy with ⌘C or Ctrl+C. */
function CopyByHandDialog({ text, onClose }: { text: string; onClose: () => void }) {
  const box = useRef<HTMLTextAreaElement>(null);
  // After the dialog has opened (it takes focus itself), select the prompt.
  useEffect(() => {
    const id = requestAnimationFrame(() => {
      box.current?.focus();
      box.current?.select();
    });
    return () => cancelAnimationFrame(id);
  }, []);
  return (
    <Dialog title="Copy the prompt" onClose={onClose}>
      <p className="muted small">This browser didn't let Prova copy it. Press ⌘C (Ctrl+C) to copy the selected text.</p>
      <textarea className="copy-by-hand" readOnly value={text} rows={5} ref={box} onFocus={(e) => e.currentTarget.select()} />
      <div className="dialog-actions">
        <button type="button" className="button" onClick={onClose}>
          Done
        </button>
      </div>
    </Dialog>
  );
}

/** A comment box with Save and Cancel. Enter with Cmd or Ctrl saves; Escape cancels. */
export function Composer({ placeholder, submit, onCancel, autoFocus, label = "Comment", initial = "" }: {
  placeholder: string;
  submit: (body: string) => Promise<unknown>;
  onCancel?: () => void;
  autoFocus?: boolean;
  label?: string;
  /** Text to start from, when editing. */
  initial?: string;
}) {
  const [body, setBody] = useState(initial);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const save = async () => {
    if (!body.trim() || busy) return;
    setBusy(true);
    setErr("");
    try {
      await submit(body.trim());
      setBody("");
    } catch (e) {
      setErr(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="composer">
      <textarea
        value={body}
        placeholder={placeholder}
        aria-label={placeholder}
        rows={initial ? Math.min(8, Math.max(2, initial.split("\n").length + 1)) : 2}
        autoFocus={autoFocus}
        onFocus={(e) => initial && e.currentTarget.setSelectionRange(e.currentTarget.value.length, e.currentTarget.value.length)}
        onChange={(e) => setBody(e.target.value)}
        onKeyDown={(e) => {
          e.stopPropagation();
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            save();
          }
          if (e.key === "Escape" && onCancel) {
            e.preventDefault();
            onCancel();
          }
        }}
      />
      {err && <p className="composer-error">{err}</p>}
      <div className="composer-actions">
        {onCancel && (
          <button type="button" className="button small" onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="button" className="button small primary" onClick={save} disabled={busy || !body.trim() || (!!initial && body.trim() === initial.trim())}>
          {label}
        </button>
      </div>
    </div>
  );
}

function Who({ c }: { c: Comment }) {
  const agent = c.author?.kind === AuthorKind.AGENT;
  return (
    <div className="comment-who">
      <span className="strong">{c.author?.displayName || "Someone"}</span>
      {agent && <span className="pill tiny">agent</span>}
      <span className="muted">{ago(date(c.createTime))}</span>
      {c.editTime && (
        <span className="muted" title={`Edited ${date(c.editTime)?.toLocaleString() ?? ""}`}>
          · edited
        </span>
      )}
    </div>
  );
}

/** One thread: the comment, its replies, a reply box, and Resolve. */
export function Thread({ t, onChange, active, onSelect, image }: {
  t: Comment;
  onChange: () => void;
  active?: boolean;
  onSelect?: () => void;
  /** Where the thread is pinned, shown above it in the proof's comment list. */
  image?: ReactNode;
}) {
  const [replying, setReplying] = useState(false);
  /** The comment or reply being edited. */
  const [editing, setEditing] = useState("");
  const [busy, setBusy] = useState(false);
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    try {
      await f();
      onChange();
    } catch (e) {
      alert(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  const del = (c: Comment) => {
    if (confirm(c.parentId ? "Delete this reply?" : "Delete this comment and its replies?")) act(() => api.deleteComment({ id: c.id }));
  };
  /** The text of a comment, or a box to change it while its author edits it. */
  const body = (c: Comment) =>
    editing === c.id ? (
      <Composer
        placeholder="Comment…"
        label="Save"
        initial={c.body}
        autoFocus
        onCancel={() => setEditing("")}
        submit={async (text) => {
          await api.editComment({ id: c.id, body: text });
          setEditing("");
          onChange();
        }}
      />
    ) : (
      <p className="comment-body">{c.body}</p>
    );
  const edit = (c: Comment) =>
    c.canEdit && (
      <button type="button" className="link small" onClick={() => { setReplying(false); setEditing(c.id); }} disabled={busy}>
        Edit
      </button>
    );
  return (
    <article
      className={`thread ${t.resolved ? "resolved" : ""} ${active ? "active" : ""}`}
      id={`comment-${t.id}`}
      onClick={(e) => onSelect && !(e.target as HTMLElement).closest("button, textarea, a") && onSelect()}
    >
      <div className="thread-head">
        <span className={`pin-badge ${t.resolved ? "resolved" : ""}`} aria-label={`Comment ${t.number}`}>
          {t.number}
        </span>
        <Who c={t} />
        {t.severity > 0 && <span className={`pill tiny severity-${t.severity}`}>{severityLabels[t.severity]}</span>}
        {t.category > 0 && <span className="pill tiny">{categoryLabels[t.category]}</span>}
        <LanePill laneId={t.laneId} criterion={t.criterion} />
        {t.resolved && <span className="pill tiny good">Resolved</span>}
      </div>
      {image}
      {body(t)}
      {t.replies.map((r) => (
        <div key={r.id} className="reply">
          <Who c={r} />
          {body(r)}
          {editing !== r.id && (r.canEdit || r.canDelete) && (
            <div className="thread-actions">
              {edit(r)}
              {r.canDelete && (
                <button type="button" className="link small muted-link" onClick={() => del(r)} disabled={busy}>
                  Delete
                </button>
              )}
            </div>
          )}
        </div>
      ))}
      {t.resolved && t.resolvedBy && <p className="muted small">Resolved by {t.resolvedBy.displayName}</p>}
      {replying ? (
        <Composer
          placeholder="Reply…"
          label="Reply"
          autoFocus
          onCancel={() => setReplying(false)}
          submit={async (body) => {
            await api.addComment({ parentId: t.id, body });
            setReplying(false);
            onChange();
          }}
        />
      ) : editing === t.id ? null : (
        <div className="thread-actions">
          <button type="button" className="link small" onClick={() => { setEditing(""); setReplying(true); }}>
            Reply
          </button>
          {t.canResolve && (
            <button type="button" className="link small" disabled={busy} onClick={() => act(() => api.resolveComment({ id: t.id, resolved: !t.resolved }))}>
              {t.resolved ? "Reopen" : "Resolve"}
            </button>
          )}
          {edit(t)}
          {t.canDelete && (
            <button type="button" className="link small muted-link" disabled={busy} onClick={() => del(t)}>
              Delete
            </button>
          )}
        </div>
      )}
    </article>
  );
}

/** Pins of the open threads on a gallery image, positioned by their relative coordinates. */
export function PinMarkers({ threads, onOpen }: { threads: Comment[]; onOpen: (t: Comment) => void }) {
  return (
    <>
      {threads
        .filter((t) => t.pin && !t.resolved)
        .map((t) => (
          <span
            key={t.id}
            role="button"
            tabIndex={0}
            className="pin small"
            style={{ left: `${t.pin!.x * 100}%`, top: `${t.pin!.y * 100}%` }}
            title={t.body}
            aria-label={`Comment ${t.number}: ${t.body}`}
            onClick={(e) => {
              e.stopPropagation();
              onOpen(t);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                e.stopPropagation();
                onOpen(t);
              }
            }}
          >
            {t.number}
          </span>
        ))}
    </>
  );
}

/** The proof's review comments: every thread and a box for a comment on the whole proof.
 *  The proof page's agent box hands them to a coding agent. */
export function CommentsSection({ proofId, threads, evidence, stepOf, onChange, onOpenPin }: {
  proofId: string;
  threads: Comment[];
  evidence: Evidence[];
  stepOf: (e: Evidence) => number;
  onChange: () => void;
  onOpenPin: (t: Comment) => void;
}) {
  const [showResolved, setShowResolved] = useState(false);
  const open = threads.filter((t) => !t.resolved);
  const resolved = threads.length - open.length;
  const shown = showResolved ? threads : open;
  const byId = new Map(evidence.map((e) => [e.id, e]));
  return (
    <section className="comments-section" id="comments">
      <div className="comments-head">
        <h2>Comments</h2>
        <span className="muted">{open.length ? `${open.length} open` : "None open"}</span>
        <span className="spacer" />
        {resolved > 0 && (
          <label className="check small">
            <input type="checkbox" checked={showResolved} onChange={(e) => setShowResolved(e.target.checked)} /> Show {resolved} resolved
          </label>
        )}
      </div>
      {shown.length === 0 && (
        <p className="muted">
          {threads.length === 0 ? "No comments yet. Open a screenshot or video and click a spot on it to comment there, or comment on the whole proof below." : "Every comment is resolved."}
        </p>
      )}
      <div className="thread-list">
        {shown.map((t) => {
          const e = t.evidenceId ? byId.get(t.evidenceId) : undefined;
          const where = e?.kind === EvidenceKind.VIDEO ? (
            <button type="button" className="thread-where" onClick={() => onOpenPin(t)}>
              <span className="thread-thumb thread-video" aria-hidden>
                ▶
              </span>
              <span>
                {stepOf(e) ? `Step ${stepOf(e)} · ` : ""}
                {e.title || "Video"} · {rangeLabel(t)}
              </span>
            </button>
          ) : e ? (
            <button type="button" className="thread-where" onClick={() => onOpenPin(t)}>
              <span className="thread-thumb">
                <img src={e.url} alt="" loading="lazy" />
                {t.pin && <span className="pin tiny" style={{ left: `${t.pin.x * 100}%`, top: `${t.pin.y * 100}%` }} />}
              </span>
              <span>
                {stepOf(e) ? `Step ${stepOf(e)} · ` : ""}
                {e.title || "Screenshot"}
              </span>
            </button>
          ) : undefined;
          return <Thread key={t.id} t={t} onChange={onChange} image={where} />;
        })}
      </div>
      <Composer placeholder="Comment on the whole proof…" submit={(body) => api.addComment({ proofId, body }).then(onChange)} />
    </section>
  );
}
