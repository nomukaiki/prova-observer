import { useState } from "react";
import { applications, date, errorMessage, proofs } from "../api";
import { ago } from "../format";
import type { Application, ApplicationPerson } from "../gen/prova/v1/application_pb";
import { AuthorKind, ProofFolder, ReviewVerdict, type Proof, type ProofReviewer } from "../gen/prova/v1/proof_pb";
import { initials, nameList, waitingNames } from "../people";
import { useAsync } from "../useAsync";
import { ErrorBox, Loading, useMenu } from "./ui";

// Owners and reviewers of an application, and the people asked to review a proof (ADR 0056).

function Avatar({ name }: { name: string }) {
  return (
    <span className="avatar" aria-hidden>
      {initials(name)}
    </span>
  );
}

/** Who a proof in a list waits for: this person first, else the others by name. */
export function WaitingPill({ p }: { p: Proof }) {
  if (p.waitingForMe) return <span className="pill waiting-pill">Waiting for you</span>;
  const names = waitingNames(p);
  if (names.length === 0) return null;
  return (
    <span className="pill" title={`Waiting for ${nameList(names)}`}>
      Waiting for {names.length > 2 ? `${names[0]} and ${names.length - 1} others` : nameList(names)}
    </span>
  );
}

const verdictMarks: Record<number, { icon: string; cls: string; label: string }> = {
  [ReviewVerdict.APPROVED]: { icon: "✓", cls: "review-approved", label: "approved" },
  [ReviewVerdict.CHANGES_REQUESTED]: { icon: "±", cls: "review-changes", label: "requested changes" },
  [ReviewVerdict.REJECTED]: { icon: "✕", cls: "review-rejected", label: "rejected it" },
};

/** What a reviewer did, or is waited for, in words. */
function stateOf(r: ProofReviewer): string {
  const v = r.review && verdictMarks[r.review.verdict];
  if (v) return `${v.label} ${ago(date(r.review!.reviewTime))}`;
  return r.waiting ? "has not reviewed it yet" : "is not needed any more";
}

/** The people asked to review a proof and what each said, with a menu to ask someone else. */
export function Reviewers({ p, meId, canAsk, onChange }: { p: Proof; meId: string; canAsk: boolean; onChange: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const editable = canAsk && !p.review && p.supersededBy.length === 0 && p.folder === ProofFolder.INBOX;
  if (p.reviewers.length === 0 && !editable) return null;
  const change = async (req: { reviewers?: string[]; remove?: string[] }) => {
    setBusy(true);
    setError("");
    try {
      await proofs.requestReview({ id: p.id, ...req });
      onChange();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  };
  return (
    <section className="reviewers" aria-label="Reviewers">
      {p.reviewers.length > 0 && <h3>Reviewers</h3>}
      <ul>
        {p.reviewers.map((r) => {
          const id = r.reviewer?.id ?? "";
          const name = r.reviewer?.displayName ?? "";
          const mark = r.review && verdictMarks[r.review.verdict];
          const why = r.source === "asked" && r.askedBy ? `, asked by ${r.askedBy.displayName}` : r.source === "application" ? `, reviews every proof in ${p.app}` : "";
          return (
            <li key={`${r.reviewer?.kind}-${id}`} className={`reviewer${r.waiting ? " waiting" : mark ? "" : " idle"}`} title={`${name} ${stateOf(r)}${why}`}>
              <Avatar name={name} />
              <span>
                {name}
                {id === meId && <span className="muted"> (you)</span>}
              </span>
              <span className={`reviewer-mark ${mark?.cls ?? ""}`} aria-hidden>
                {mark?.icon ?? (r.waiting ? "○" : "")}
              </span>
              <span className="sr-only">{stateOf(r)}</span>
              {editable && r.source !== "" && !r.review && r.reviewer?.kind === AuthorKind.USER && (
                <button type="button" className="reviewer-remove" disabled={busy} aria-label={`Take ${name} off this proof`} title={`Take ${name} off this proof`} onClick={() => change({ remove: [id] })}>
                  ×
                </button>
              )}
            </li>
          );
        })}
        {editable && (
          <li>
            <AskMenu p={p} meId={meId} busy={busy} onPick={(id) => change({ reviewers: [id] })} />
          </li>
        )}
      </ul>
      {error && <p className="error-text small">{error}</p>}
    </section>
  );
}

function AskMenu({ p, meId, busy, onPick }: { p: Proof; meId: string; busy: boolean; onPick: (id: string) => void }) {
  const { open, setOpen, ref } = useMenu();
  return (
    <div className="more-menu ask-menu" ref={ref}>
      <button type="button" className="button small" aria-haspopup="menu" aria-expanded={open} disabled={busy} onClick={() => setOpen(!open)}>
        Ask someone <span aria-hidden>▾</span>
      </button>
      {open && <AskList p={p} meId={meId} onPick={(id) => (setOpen(false), onPick(id))} />}
    </div>
  );
}

function AskList({ p, meId, onPick }: { p: Proof; meId: string; onPick: (id: string) => void }) {
  const team = useAsync(() => applications.listReviewers({ application: p.app }), [p.app]);
  const [query, setQuery] = useState("");
  // Someone already asked by name, or who has reviewed it, has nothing more to be asked.
  const done = new Set(p.reviewers.filter((r) => r.source === "asked" || r.review).map((r) => r.reviewer?.id));
  const people = (team.data?.people ?? []).filter((x) => x.canReview && !done.has(x.userId));
  const q = query.trim().toLowerCase();
  const shown = people.filter((x) => !q || x.name.toLowerCase().includes(q) || x.email.toLowerCase().includes(q));
  return (
    <div className="more-pop app-pop" role="menu" aria-label="Ask someone to review">
      {people.length > 8 && <input type="search" className="ask-search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Search people" aria-label="Search people" autoFocus />}
      <div className="app-pop-list">
        {shown.map((x) => (
          <button key={x.userId} type="button" role="menuitem" className="menu-item" title={x.email} onClick={() => onPick(x.userId)}>
            <Avatar name={x.name} />
            {x.name}
            {x.userId === meId && <span className="muted">(you)</span>}
          </button>
        ))}
        {team.error ? (
          <p className="error-text small ask-note">{errorMessage(team.error)}</p>
        ) : !team.data ? (
          <p className="muted small ask-note">Loading…</p>
        ) : (
          shown.length === 0 && <p className="muted small ask-note">{q ? "Nobody by that name can review it" : "Everyone who can review it is asked"}</p>
        )}
      </div>
    </div>
  );
}

/** An application's People page: its owners and reviewers. Every change saves at once. */
export function AppPeople({ a, meId, manage, onChange }: { a: Application; meId: string; manage: boolean; onChange: () => void }) {
  const team = useAsync(() => applications.listReviewers({ application: a.id }), [a.id], ["apps"]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (team.error) return <ErrorBox error={team.error} retry={team.reload} />;
  if (!team.data) return <Loading />;
  const named = team.data.people.filter((x) => x.owner || x.reviewer);
  const others = team.data.people.filter((x) => x.canReview && !x.owner && !x.reviewer);
  const reviewers = named.filter((x) => x.reviewer);
  const asked = (reviewers.length > 0 ? reviewers : named).filter((x) => x.canReview);
  const save = async (people: ApplicationPerson[], reviewRule = "") => {
    setBusy(true);
    setError("");
    try {
      await applications.setApplicationPeople({
        id: a.id,
        people: people.filter((x) => x.owner || x.reviewer).map((x) => ({ userId: x.userId, owner: x.owner, reviewer: x.reviewer })),
        reviewRule,
      });
      onChange();
      team.reload();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  };
  const set = (x: ApplicationPerson, v: Partial<ApplicationPerson>) => save(named.map((y) => (y.userId === x.userId ? { ...y, ...v } : y)));
  return (
    <section>
      <div className="section-head">
        <div>
          <h2>People</h2>
          <p className="muted">Reviewers are asked to review every proof. Owners look after the application, and are asked when it has no reviewers.</p>
        </div>
      </div>
      <div className="card app-people">
        {named.length === 0 ? (
          <p className="muted">Nobody yet, so anyone who can review may approve a proof.</p>
        ) : (
          <table className="table stack">
            <thead>
              <tr>
                <th>Person</th>
                <th>Owner</th>
                <th>Reviewer</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {named.map((x) => (
                <tr key={x.userId}>
                  <td className="primary">
                    <span className="person">
                      <Avatar name={x.name} />
                      <span>
                        <span className="strong">{x.name}</span>
                        {x.userId === meId && <span className="muted small"> (you)</span>} <span className="muted small">{x.email}</span>
                        {!x.canReview && <span className="person-warn small">Not asked: {x.reason}</span>}
                      </span>
                    </span>
                  </td>
                  <td data-label="Owner">
                    <input type="checkbox" checked={x.owner} disabled={!manage || busy} aria-label={`${x.name} is an owner`} onChange={(e) => set(x, { owner: e.target.checked })} />
                  </td>
                  <td data-label="Reviewer">
                    <input type="checkbox" checked={x.reviewer} disabled={!manage || busy} aria-label={`${x.name} is a reviewer`} onChange={(e) => set(x, { reviewer: e.target.checked })} />
                  </td>
                  <td className="actions">
                    {manage && (
                      <button className="link danger" disabled={busy} onClick={() => set(x, { owner: false, reviewer: false })}>
                        Remove
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {manage && others.length > 0 && (
          <div className="inline-form access-add">
            <select
              value=""
              disabled={busy}
              aria-label="Add a person"
              onChange={(e) => {
                const x = others.find((y) => y.userId === e.target.value);
                if (x) save([...named, { ...x, reviewer: true }]);
              }}
            >
              <option value="">Add a reviewer…</option>
              {others.map((x) => (
                <option key={x.userId} value={x.userId}>
                  {x.name} ({x.email})
                </option>
              ))}
            </select>
          </div>
        )}
        {asked.length > 1 && (
          <label className="review-rule">
            <span>A proof needs approval from</span>
            <select value={a.reviewRule || "one"} disabled={!manage || busy} onChange={(e) => save(named, e.target.value)}>
              <option value="one">one {reviewers.length > 0 ? "reviewer" : "owner"}</option>
              <option value="all">every {reviewers.length > 0 ? "reviewer" : "owner"}</option>
            </select>
          </label>
        )}
        {error && <p className="error-text">{error}</p>}
      </div>
    </section>
  );
}
