import { useState, type FormEvent } from "react";
import { access, errorMessage, lanes as api, proofs } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { date } from "../api";
import type { Application } from "../gen/prova/v1/application_pb";
import type { Agent } from "../gen/prova/v1/access_pb";
import type { ReviewLane } from "../gen/prova/v1/lane_pb";
import { ReviewVerdict, type Proof, type ProofLane, type ProofReview } from "../gen/prova/v1/proof_pb";
import { CommentCategory, CommentSeverity } from "../gen/prova/v1/comment_pb";
import { categoryLabels, severityLabels } from "../roles";
import { Dialog, Empty, ErrorBox, Loading } from "./ui";
import { ReviewBadge } from "./ProofReview";

// Review lanes (ADR 0044): an application's own kinds of review (design, legal, anything
// the team names), each with criteria and instructions for its reviewers. A proof gets one
// verdict per lane, then its own once every required lane is settled. Lanes can be written
// here or installed from a review expert package on GitHub.

/** The review expert packages that ship with Prova, as quick picks when installing. */
const starterExperts = [
  { name: "Accessibility", hint: "WCAG 2.2 AA: contrast, keyboard, focus, labels", location: "github.com/nomukaiki/prova-observer/experts/accessibility@main" },
  { name: "UX copy", hint: "Plain words, actions, errors, empty states", location: "github.com/nomukaiki/prova-observer/experts/ux-copy@main" },
  { name: "Privacy", hint: "Consent, minimal data, notices, leaks", location: "github.com/nomukaiki/prova-observer/experts/privacy@main" },
];

const signOffLabels: Record<string, string> = {
  any: "An agent or a person settles it",
  person: "A person confirms",
};

type Criterion = { id: string; title: string; description: string; severity: CommentSeverity; category: CommentCategory };
type Draft = {
  id: string;
  name: string;
  description: string;
  instructions: string;
  required: boolean;
  signOff: string;
  reviewerIds: string[];
  criteria: Criterion[];
};

function draftOf(l?: ReviewLane): Draft {
  return {
    id: l?.id ?? "",
    name: l?.name ?? "",
    description: l?.description ?? "",
    instructions: l?.instructions ?? "",
    required: l?.required ?? true,
    signOff: l?.signOff || "any",
    reviewerIds: l?.reviewerIds ?? [],
    criteria: (l?.criteria ?? []).map((c) => ({ id: c.id, title: c.title, description: c.description, severity: c.severity, category: c.category })),
  };
}

/** Applications > app > Review lanes. */
export function ReviewLanes({ a, manage }: { a: Application; manage: boolean }) {
  const res = useAsync(() => api.listReviewLanes({ application: a.id }), [a.id], ["apps"]);
  const agents = useAsync(() => (manage ? access.listAgents({}) : Promise.resolve(undefined)), [manage]);
  const [editing, setEditing] = useState<ReviewLane | "new" | null>(null);
  const [installing, setInstalling] = useState<ReviewLane | "new" | null>(null);
  const [error, setError] = useState("");
  const reviewers = (agents.data?.agents ?? []).filter((g) => g.roles.includes("reviewer"));
  const nameOf = (id: string) => agents.data?.agents.find((g) => g.id === id)?.name ?? "a removed client";
  const remove = async (l: ReviewLane) => {
    if (!confirm(`Delete the ${l.name} lane? Proofs keep the verdicts they already have.`)) return;
    setError("");
    try {
      await api.deleteReviewLane({ id: l.id });
      res.reload();
    } catch (e) {
      setError(errorMessage(e));
    }
  };
  if (res.error) return <ErrorBox error={res.error} retry={res.reload} />;
  if (!res.data) return <Loading />;
  const list = res.data.lanes;
  return (
    <section className="review-lanes">
      <div className="section-head">
        <div>
          <h2>Review lanes</h2>
          <p className="muted">
            The kinds of review {a.name}'s proofs go through: design, accessibility, legal or anything your team checks. Each lane has its own criteria and reviewers. A proof is approved once every required lane approves; one sending it back
            sends it back at once.
          </p>
        </div>
        {manage && (
          <div className="lane-actions">
            <button className="button" onClick={() => setInstalling("new")}>
              Install expert…
            </button>
            <button className="button primary" onClick={() => setEditing("new")}>
              Add lane
            </button>
          </div>
        )}
      </div>
      {error && <p className="error-text">{error}</p>}
      {list.length === 0 ? (
        <Empty title="No review lanes yet">
          <p>Without lanes, a proof has one verdict from any reviewer. Add a lane for each kind of review your team does, or install a review expert to start from its criteria and instructions.</p>
        </Empty>
      ) : (
        <ul className="lane-list">
          {list.map((l) => (
            <li key={l.id} className="card lane-card">
              <div className="lane-head">
                <div>
                  <h3>
                    {l.name}
                    {l.required ? <span className="pill tiny">Required</span> : <span className="pill tiny muted-pill">Optional</span>}
                  </h3>
                  {l.description && <p className="muted small lane-desc">{l.description}</p>}
                </div>
                {manage && (
                  <div className="lane-buttons">
                    {l.source && (
                      <button className="link small" onClick={() => setInstalling(l)} title="Install a newer version of the package onto this lane">
                        Upgrade
                      </button>
                    )}
                    <button className="link small" onClick={() => setEditing(l)}>
                      Edit
                    </button>
                    <button className="link small danger" onClick={() => remove(l)}>
                      Delete
                    </button>
                  </div>
                )}
              </div>
              <dl className="lane-facts small">
                <dt>Settled by</dt>
                <dd>{signOffLabels[l.signOff] ?? l.signOff}</dd>
                <dt>Reviewers</dt>
                <dd>{l.reviewerIds.length ? l.reviewerIds.map(nameOf).join(", ") : "Any reviewer client, and people who edit the app"}</dd>
                <dt>Criteria</dt>
                <dd>
                  {l.criteria.length === 0 ? (
                    <span className="muted">None: reviewers follow the instructions</span>
                  ) : (
                    <ul className="criteria-chips">
                      {l.criteria.map((c) => (
                        <li key={c.id} title={c.description}>
                          {c.title}
                          {c.severity !== CommentSeverity.UNSPECIFIED && <span className={`pill tiny severity-${c.severity}`}>{severityLabels[c.severity]}</span>}
                        </li>
                      ))}
                    </ul>
                  )}
                </dd>
                {l.source && (
                  <>
                    <dt>From</dt>
                    <dd>
                      <a href={`https://${l.source.location.split("@")[0]}`} target="_blank" rel="noreferrer">
                        {l.source.name} {l.source.version}
                      </a>
                      {l.source.license && <span className="muted"> · {l.source.license}</span>}
                      {l.source.modified && <span className="pill tiny warn">changed here</span>}
                    </dd>
                  </>
                )}
              </dl>
            </li>
          ))}
        </ul>
      )}
      {editing && (
        <LaneEditor
          a={a}
          lane={editing === "new" ? undefined : editing}
          reviewers={reviewers}
          onClose={() => setEditing(null)}
          onDone={() => (setEditing(null), res.reload())}
        />
      )}
      {installing && (
        <InstallDialog a={a} lane={installing === "new" ? undefined : installing} onClose={() => setInstalling(null)} onDone={() => (setInstalling(null), res.reload())} />
      )}
    </section>
  );
}

function LaneEditor({ a, lane, reviewers, onClose, onDone }: { a: Application; lane?: ReviewLane; reviewers: Agent[]; onClose: () => void; onDone: () => void }) {
  const [d, setD] = useState<Draft>(draftOf(lane));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const set = (patch: Partial<Draft>) => setD({ ...d, ...patch });
  const setCrit = (i: number, patch: Partial<Criterion>) => set({ criteria: d.criteria.map((c, j) => (j === i ? { ...c, ...patch } : c)) });
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.saveReviewLane({ lane: { ...d, applicationId: a.id } });
      onDone();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };
  return (
    <Dialog title={lane ? `Edit ${lane.name}` : "Add a review lane"} onClose={onClose} wide>
      <form onSubmit={submit} className="lane-form">
        {lane?.source && (
          <p className="muted small">
            Installed from {lane.source.name} {lane.source.version}. Changing its criteria or instructions marks it as changed here; upgrading later replaces them with the package's.
          </p>
        )}
        <label className="field">
          <span>Name</span>
          <input value={d.name} onChange={(e) => set({ name: e.target.value })} maxLength={60} placeholder="Design" required autoFocus />
        </label>
        <label className="field">
          <span>What it covers (optional)</span>
          <input value={d.description} onChange={(e) => set({ description: e.target.value })} maxLength={1000} placeholder="Layout, spacing and components follow the design system" />
        </label>
        <div className="lane-row">
          <label className="check">
            <input type="checkbox" checked={d.required} onChange={(e) => set({ required: e.target.checked })} />
            <span>
              Required
              <span className="muted small"> · the proof is approved only when this lane approves</span>
            </span>
          </label>
          <label className="field inline">
            <span>Settled by</span>
            <select value={d.signOff} onChange={(e) => set({ signOff: e.target.value })}>
              <option value="any">An agent or a person</option>
              <option value="person">A person confirms (an agent may go first)</option>
            </select>
          </label>
        </div>
        <fieldset className="field">
          <legend>Reviewer clients</legend>
          {reviewers.length === 0 ? (
            <p className="muted small">No MCP client has the reviewer role yet. Any reviewer client you add later may review in this lane; give one the role in Settings &gt; MCP clients.</p>
          ) : (
            <div className="reviewer-picks">
              {reviewers.map((g) => (
                <label key={g.id} className="check">
                  <input
                    type="checkbox"
                    checked={d.reviewerIds.includes(g.id)}
                    onChange={(e) => set({ reviewerIds: e.target.checked ? [...d.reviewerIds, g.id] : d.reviewerIds.filter((x) => x !== g.id) })}
                  />
                  <span>{g.name}</span>
                </label>
              ))}
              <p className="muted small">None ticked: any reviewer client may review in this lane. People who edit the app always can.</p>
            </div>
          )}
        </fieldset>
        <fieldset className="field">
          <legend>Criteria</legend>
          <p className="muted small">What reviewers check. Each item they raise can point at one, so builders see which rule it is about.</p>
          {d.criteria.map((c, i) => (
            <div key={i} className="criterion-row">
              <input aria-label="Id" className="crit-id" value={c.id} onChange={(e) => setCrit(i, { id: e.target.value })} placeholder="spacing" required />
              <input aria-label="Title" className="crit-title" value={c.title} onChange={(e) => setCrit(i, { title: e.target.value })} placeholder="Spacing follows the 8 px grid" required />
              <select aria-label="Severity" value={c.severity} onChange={(e) => setCrit(i, { severity: Number(e.target.value) })}>
                {severityLabels.map((l, v) => (
                  <option key={v} value={v}>
                    {l || "Severity"}
                  </option>
                ))}
              </select>
              <select aria-label="Category" value={c.category} onChange={(e) => setCrit(i, { category: Number(e.target.value) })}>
                {categoryLabels.map((l, v) => (
                  <option key={v} value={v}>
                    {l || "Category"}
                  </option>
                ))}
              </select>
              <button type="button" className="link small" aria-label={`Remove ${c.title || "criterion"}`} onClick={() => set({ criteria: d.criteria.filter((_, j) => j !== i) })}>
                ✕
              </button>
              <input aria-label="Description" className="crit-desc" value={c.description} onChange={(e) => setCrit(i, { description: e.target.value })} placeholder="How to tell it passes (optional)" />
            </div>
          ))}
          <button type="button" className="button small" onClick={() => set({ criteria: [...d.criteria, { id: "", title: "", description: "", severity: 0, category: 0 }] })}>
            Add criterion
          </button>
        </fieldset>
        <label className="field">
          <span>Instructions for reviewers (Markdown)</span>
          <textarea
            value={d.instructions}
            onChange={(e) => set({ instructions: e.target.value })}
            rows={8}
            placeholder={"How to judge this lane, and your team's context: links to the design system, brand rules, policies.\nReviewer agents read this before every review."}
          />
        </label>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy}>
            {busy ? "Saving…" : lane ? "Save" : "Add lane"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function InstallDialog({ a, lane, onClose, onDone }: { a: Application; lane?: ReviewLane; onClose: () => void; onDone: () => void }) {
  const [location, setLocation] = useState(lane?.source?.location.replace(/@.*$/, "") ?? "");
  const [preview, setPreview] = useState<{ lane?: ReviewLane; evidence: string[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const look = async (loc: string) => {
    setLocation(loc);
    setBusy(true);
    setError("");
    setPreview(null);
    try {
      setPreview(await api.previewExpert({ location: loc }));
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  };
  const install = async () => {
    setBusy(true);
    setError("");
    try {
      await api.installExpert({ application: a.id, location, laneId: lane?.id ?? "" });
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  };
  const p = preview?.lane;
  return (
    <Dialog title={lane ? `Upgrade ${lane.name}` : "Install a review expert"} onClose={onClose} wide>
      <p className="muted">
        A review expert is a package of criteria and instructions anyone can write and share: a folder with <code>expert.yaml</code> and <code>SKILL.md</code> in a public GitHub repository. Installing it adds a lane you can still edit.
        {lane && " Upgrading replaces this lane's criteria and instructions and keeps its name, reviewers and settings."}
      </p>
      {!lane && (
        <div className="expert-picks">
          {starterExperts.map((x) => (
            <button key={x.location} type="button" className={`expert-pick ${location === x.location ? "on" : ""}`} onClick={() => look(x.location)} disabled={busy}>
              <strong>{x.name}</strong>
              <span className="muted small">{x.hint}</span>
            </button>
          ))}
        </div>
      )}
      <form
        className="install-row"
        onSubmit={(e) => {
          e.preventDefault();
          look(location);
        }}
      >
        <label className="field grow">
          <span>GitHub location</span>
          <input value={location} onChange={(e) => setLocation(e.target.value)} placeholder="github.com/owner/repo/folder@v1.0.0" required />
        </label>
        <button className="button" disabled={busy || !location.trim()}>
          {busy && !p ? "Reading…" : "Preview"}
        </button>
      </form>
      {p && (
        <div className="card expert-preview">
          <h3>
            {p.name} <span className="muted small">{p.source?.version}</span>
            {p.source?.license && <span className="pill tiny">{p.source.license}</span>}
          </h3>
          <p className="small">{p.description}</p>
          <p className="muted small">
            {p.required ? "Required" : "Optional"} · {signOffLabels[p.signOff]}
            {preview!.evidence.length > 0 && <> · looks at {preview!.evidence.join(", ")}</>}
          </p>
          <ul className="criteria-list small">
            {p.criteria.map((c) => (
              <li key={c.id}>
                <strong>{c.title}</strong>
                {c.severity !== CommentSeverity.UNSPECIFIED && <span className={`pill tiny severity-${c.severity}`}>{severityLabels[c.severity]}</span>}
                {c.description && <div className="muted">{c.description}</div>}
              </li>
            ))}
          </ul>
          <details>
            <summary className="small">Instructions ({p.instructions.length.toLocaleString()} characters)</summary>
            <pre className="instructions-preview">{p.instructions}</pre>
          </details>
        </div>
      )}
      {error && <p className="error-text">{error}</p>}
      <div className="dialog-actions">
        <button type="button" className="button" onClick={onClose}>
          Cancel
        </button>
        <button className="button primary" disabled={busy || !p} onClick={install}>
          {busy && p ? "Installing…" : lane ? "Upgrade lane" : "Install as a lane"}
        </button>
      </div>
    </Dialog>
  );
}

const laneStates: Record<string, { cls: string; icon: string; label: string }> = {
  waiting: { cls: "lane-waiting", icon: "○", label: "Waiting" },
  awaiting_sign_off: { cls: "lane-signoff", icon: "◐", label: "Waiting for a person" },
  approved: { cls: "review-approved", icon: "✓", label: "Approved" },
  changes_requested: { cls: "review-changes", icon: "±", label: "Changes requested" },
  rejected: { cls: "review-rejected", icon: "✕", label: "Rejected" },
};

function by(r?: ProofReview) {
  if (!r) return "";
  return `${r.reviewer?.displayName || "a reviewer"} · ${ago(date(r.reviewTime))}`;
}

/** Where a proof stands in each review lane of its app, with each lane's verdicts; people
 *  who can review give a lane verdict or confirm an agent's. */
export function ProofLanes({ p, canReview, onChange }: { p: Proof; canReview: boolean; onChange: () => void }) {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [asking, setAsking] = useState<{ lane: ProofLane; verdict: ReviewVerdict } | null>(null);
  if (p.lanes.length === 0) return null;
  const settled = !!p.review;
  const review = async (lane: ProofLane, verdict: ReviewVerdict, note = "") => {
    setBusy(lane.laneId);
    setError("");
    try {
      await proofs.reviewProof({ id: p.id, laneId: lane.laneId, verdict, note });
      setAsking(null);
      onChange();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy("");
  };
  const required = p.lanes.filter((l) => l.required);
  const done = required.filter((l) => l.state === "approved").length;
  return (
    <section className="proof-lanes" aria-label="Review lanes">
      <div className="proof-lanes-head">
        <h3>Review lanes</h3>
        <span className="muted small">
          {required.length > 0 ? `${done} of ${required.length} required approved` : "No lane is required"}
          {settled && " · the proof has its verdict"}
        </span>
      </div>
      <ul>
        {p.lanes.map((l) => {
          const s = laneStates[l.state] ?? laneStates.waiting;
          const agentFirst = l.agentReview && !l.personReview;
          return (
            <li key={l.laneId} className={`proof-lane ${s.cls}`}>
              <span className={`lane-icon ${s.cls}`} aria-hidden>
                {s.icon}
              </span>
              <div className="proof-lane-main">
                <div className="proof-lane-title">
                  <strong>{l.name}</strong>
                  {!l.required && <span className="pill tiny muted-pill">Optional</span>}
                  {l.openBlockerCount > 0 && (
                    <a className="pill tiny blocker-pill" href="#comments">
                      {l.openBlockerCount} blocker{l.openBlockerCount === 1 ? "" : "s"}
                    </a>
                  )}
                  <span className="muted small">{s.label}</span>
                </div>
                {l.agentReview && (
                  <div className="small lane-verdict">
                    <ReviewBadge verdict={l.agentReview.verdict} /> <span className="pill tiny">agent</span> {by(l.agentReview)}
                    {l.agentReview.note && <span className="muted"> · “{l.agentReview.note}”</span>}
                  </div>
                )}
                {l.personReview && (
                  <div className="small lane-verdict">
                    <ReviewBadge verdict={l.personReview.verdict} /> {by(l.personReview)}
                    {l.personReview.note && <span className="muted"> · “{l.personReview.note}”</span>}
                  </div>
                )}
              </div>
              {canReview && !settled && (
                <div className="proof-lane-actions">
                  {agentFirst && l.agentReview!.verdict === ReviewVerdict.APPROVED ? (
                    <button className="button small approve" disabled={busy === l.laneId} onClick={() => review(l, ReviewVerdict.APPROVED)}>
                      ✓ Confirm approval
                    </button>
                  ) : (
                    !l.personReview && (
                      <button className="button small approve" disabled={busy === l.laneId} onClick={() => review(l, ReviewVerdict.APPROVED)}>
                        ✓ Approve
                      </button>
                    )
                  )}
                  {!l.personReview && (
                    <button className="button small changes" disabled={busy === l.laneId} onClick={() => setAsking({ lane: l, verdict: ReviewVerdict.CHANGES_REQUESTED })}>
                      ± Request changes…
                    </button>
                  )}
                  {l.personReview && (
                    <button className="link small" disabled={busy === l.laneId} onClick={() => review(l, ReviewVerdict.UNSPECIFIED)}>
                      Undo
                    </button>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {error && <p className="error-text small">{error}</p>}
      {asking && <LaneNoteDialog lane={asking.lane} onClose={() => setAsking(null)} onSubmit={(note) => review(asking.lane, asking.verdict, note)} />}
    </section>
  );
}

function LaneNoteDialog({ lane, onClose, onSubmit }: { lane: ProofLane; onClose: () => void; onSubmit: (note: string) => void }) {
  const [note, setNote] = useState("");
  return (
    <Dialog title={`Request changes in ${lane.name}?`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          onSubmit(note.trim());
        }}
      >
        <p className="muted">A required lane that asks for changes sends the proof back at once; the agent answers with a new proof.</p>
        <label className="field">
          <span>What should change? (optional)</span>
          <textarea value={note} onChange={(e) => setNote(e.target.value)} rows={4} maxLength={4000} autoFocus />
        </label>
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary">Request changes</button>
        </div>
      </form>
    </Dialog>
  );
}

