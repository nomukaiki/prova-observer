import { useState } from "react";
import { applications, errorMessage } from "../api";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import type { Application } from "../gen/prova/v1/application_pb";
import type { Repository } from "../gen/prova/v1/repository_pb";
import { can } from "../roles";
import { RepoPicker } from "./RepoPicker";
import { Dialog } from "./ui";

/** Whether the person may create applications and change their settings. */
export function canManage(me: GetMeResponse) {
  return (
    (me.kind === "user" || me.kind === "operator") &&
    me.scopes.includes("admin") &&
    can(me, "apps")
  );
}

/** Whether the application has no repository now (ADR 0055): its proofs are reviewed in Prova
 * alone. One that has since gained a repository works like any other. */
export const noRepository = (a: Application) =>
  a.withoutRepository && a.repositories.length === 0;

/** Chooses between work in a GitHub repository and work without one. */
export function RepositoryChoice({
  without,
  onChange,
  disabled = false,
}: {
  without: boolean;
  onChange: (without: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <div className="segmented" role="group" aria-label="Where the work lives">
      {[
        { value: false, label: "GitHub repository" },
        { value: true, label: "No repository" },
      ].map((o) => (
        <button
          key={o.label}
          type="button"
          className={without === o.value ? "on" : ""}
          aria-pressed={without === o.value}
          disabled={disabled}
          onClick={() => without !== o.value && onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** Creates an application, with the repositories whose proofs go in it. */
export function CreateDialog({
  repos,
  initial = [],
  hint,
  onClose,
  onCreated,
}: {
  repos: Repository[];
  /** Repositories ticked when the dialog opens. */
  initial?: string[];
  /** What else happens when it is created, shown above the form. */
  hint?: string;
  onClose: () => void;
  onCreated: (a: Application) => void;
}) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [picked, setPicked] = useState<Set<string>>(() => new Set(initial));
  const [extra, setExtra] = useState("");
  const [without, setWithout] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    const repositories = without
      ? []
      : [...picked, ...extra.split(/[\s,]+/).filter(Boolean)];
    try {
      const res = await applications.createApplication({
        name: name.trim(),
        description: description.trim(),
        repositories,
        withoutRepository: without,
      });
      onCreated(res.application!);
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  };
  return (
    <Dialog title="New application" onClose={onClose}>
      {hint && <p className="muted">{hint}</p>}
      <form onSubmit={submit}>
        <label className="field">
          <span>Name</span>
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            maxLength={64}
            placeholder="e.g. Ailama, Checkout, Admin site"
            required
            autoFocus
          />
        </label>
        <label className="field">
          <span>Description</span>
          <input
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            maxLength={500}
            placeholder="Optional"
          />
        </label>
        <div className="field">
          <span>Where the work lives</span>
          <RepositoryChoice without={without} onChange={setWithout} />
        </div>
        {without ? (
          <p className="muted small">
            For work built in a conversation or a design tool. You review its
            proofs here, and can add a repository later.
          </p>
        ) : (
          <>
            {repos.length > 0 && (
              <RepoPicker repos={repos} picked={picked} onChange={setPicked} />
            )}
            <label className="field">
              <span>
                {repos.length ? "Other repositories" : "Repositories"}
              </span>
              <input
                value={extra}
                onChange={(e) => setExtra(e.target.value)}
                placeholder="owner/name, owner/other"
              />
            </label>
          </>
        )}
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy || !name.trim()}>
            {busy ? "Creating…" : "Create"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
