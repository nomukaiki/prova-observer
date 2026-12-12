import { useState, type FormEvent } from "react";
import type { Proof } from "../gen/prova/v1/proof_pb";
import { errorMessage, proofs as api } from "../api";
import { useAsync } from "../useAsync";
import { Dialog } from "./ui";

const plural = (n: number, one: string, many = one + "s") => `${n} ${n === 1 ? one : many}`;

/** Moves proofs to an app: pick one of the team's apps, type a new one, or remove the label. */
export function MoveDialog({ proofs, onClose, onDone }: { proofs: Proof[]; onClose: () => void; onDone: () => void }) {
  const apps = useAsync(() => api.listApps({}), [], ["apps"]);
  const current = new Set(proofs.map((p) => p.app));
  const [app, setApp] = useState(current.size === 1 ? [...current][0] : "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const move = async (to: string) => {
    setBusy(true);
    setError("");
    try {
      await api.moveProofs({ ids: proofs.map((p) => p.id), app: to });
      onDone();
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (app.trim()) move(app.trim());
  };
  const title = proofs.length === 1 ? "Move proof to an app" : `Move ${plural(proofs.length, "proof")} to an app`;
  return (
    <Dialog title={title} onClose={onClose}>
      <p className="muted">Proofs are grouped by app in the list. Pick an app or type a new name, such as web, api or checkout.</p>
      <form onSubmit={submit}>
        {(apps.data?.apps.length ?? 0) > 0 && (
          <div className="chips" role="group" aria-label="Apps">
            {apps.data!.apps.map((a) => (
              <button type="button" key={a.name} className={`chip ${a.name.toLowerCase() === app.trim().toLowerCase() ? "on" : ""}`} onClick={() => setApp(a.name)}>
                {a.name} <span className="muted">{a.proofCount}</span>
              </button>
            ))}
          </div>
        )}
        <label className="field">
          <span>App</span>
          <input value={app} onChange={(e) => setApp(e.target.value)} maxLength={64} placeholder="web" autoFocus />
        </label>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          {[...current].some((a) => a) && (
            <button type="button" className="button" disabled={busy} onClick={() => move("")} style={{ marginRight: "auto" }}>
              Remove from app
            </button>
          )}
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy || !app.trim()}>
            {busy ? "Moving…" : "Move"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Confirms and moves proofs the caller may delete to the trash (Deleted), where they stay
 * for 30 days; the others are named and kept. */
export function DeleteDialog({ proofs, onClose, onDone }: { proofs: Proof[]; onClose: () => void; onDone: () => void }) {
  return (
    <RemoveDialog
      proofs={proofs}
      onClose={onClose}
      onDone={onDone}
      verb="Delete"
      busyLabel="Deleting…"
      run={(id) => api.deleteProof({ id })}
      explain={(what, _evidence, n) => (
        <p>
          {what} {n === 1 ? "moves" : "move"} to Deleted. You can restore {n === 1 ? "it" : "them"} from there for 30 days, then {n === 1 ? "it is" : "they are"} deleted
          for good with {n === 1 ? "its" : "their"} evidence. Pull request comments are updated to match.
        </p>
      )}
    />
  );
}

/** Confirms and deletes proofs in the trash for good, with their evidence. */
export function PurgeDialog({ proofs, onClose, onDone }: { proofs: Proof[]; onClose: () => void; onDone: () => void }) {
  return (
    <RemoveDialog
      proofs={proofs}
      onClose={onClose}
      onDone={onDone}
      verb="Delete forever"
      busyLabel="Deleting…"
      run={(id) => api.deleteProof({ id, permanent: true })}
      explain={(what, evidence) => (
        <p>
          {what} and {evidence === 0 ? "its steps" : plural(evidence, "evidence item")} will be deleted for good. This cannot be undone.
        </p>
      )}
    />
  );
}

function RemoveDialog({
  proofs,
  onClose,
  onDone,
  verb,
  busyLabel,
  run,
  explain,
}: {
  proofs: Proof[];
  onClose: () => void;
  onDone: () => void;
  verb: string;
  busyLabel: string;
  run: (id: string) => Promise<unknown>;
  explain: (what: string, evidence: number, n: number) => React.ReactNode;
}) {
  const deletable = proofs.filter((p) => p.canDelete);
  const kept = proofs.length - deletable.length;
  const evidence = deletable.reduce((n, p) => n + p.evidenceCount, 0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const remove = async () => {
    setBusy(true);
    setError("");
    const failed: string[] = [];
    for (const p of deletable) {
      try {
        await run(p.id);
      } catch (e) {
        failed.push(`${p.title}: ${errorMessage(e)}`);
      }
    }
    if (failed.length) {
      setError(`${plural(failed.length, "proof")} could not be deleted. ${failed.join(" ")}`);
      setBusy(false);
      return;
    }
    onDone();
  };
  const what = deletable.length === 1 ? `“${deletable[0].title}”` : plural(deletable.length, "proof");
  return (
    <Dialog
      title={deletable.length === 0 ? "You can't delete these proofs" : `${verb} ${deletable.length === 1 ? "this proof" : plural(deletable.length, "proof")}?`}
      onClose={onClose}
    >
      {deletable.length > 0 && explain(what, evidence, deletable.length)}
      {kept > 0 && (
        <p className="muted">
          {kept === proofs.length ? "These proofs were" : `${plural(kept, "selected proof")} ${kept === 1 ? "was" : "were"}`} created by someone else or their agent, so{" "}
          {kept === 1 ? "it stays" : "they stay"}. A team admin can delete any proof.
        </p>
      )}
      {error && <p className="error-text">{error}</p>}
      <div className="dialog-actions">
        <button className="button" onClick={onClose}>
          {deletable.length ? "Cancel" : "Close"}
        </button>
        {deletable.length > 0 && (
          <button className="button danger" disabled={busy} onClick={remove}>
            {busy ? busyLabel : `${verb}${deletable.length === 1 ? "" : ` ${plural(deletable.length, "proof")}`}`}
          </button>
        )}
      </div>
    </Dialog>
  );
}
