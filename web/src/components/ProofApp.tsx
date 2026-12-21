import { useState } from "react";
import { createPortal } from "react-dom";
import { applications, errorMessage, proofs } from "../api";
import { cameFrom } from "../router";
import { useAsync } from "../useAsync";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import type { Proof } from "../gen/prova/v1/proof_pb";
import { canManage, CreateDialog } from "./CreateApplication";
import { MoveDialog } from "./ProofActions";
import { AppIcon, Link, useMenu } from "./ui";

/** The top of the proof page: the list the proof is in, then its application, which opens
 * that application. A proof without one says so and offers to add it to one. */
export function ProofApp({ p, me, canAssign, onChange }: { p: Proof; me: GetMeResponse; canAssign: boolean; onChange: () => void }) {
  const from = cameFrom();
  // Opened from All proofs: back to that list, with its view and filters.
  const fromAll = from !== undefined && /^\/proofs(\?|$)/.test(from);
  return (
    <nav className="crumbs proof-crumbs" aria-label="Breadcrumb">
      {fromAll || !p.app ? <Link to={fromAll ? from : "/proofs"}>All proofs</Link> : <Link to="/">Applications</Link>}
      <span aria-hidden>/</span>
      {p.app ? (
        <Link to={`/apps/${encodeURIComponent(p.app)}`} className="proof-app" title={`Open the ${p.app} application`}>
          <AppIcon />
          {p.app}
        </Link>
      ) : (
        <>
          <span className="proof-app none">
            <AppIcon />
            No application
          </span>
          {canAssign && <AddToApp p={p} me={me} onChange={onChange} />}
        </>
      )}
    </nav>
  );
}

/** Adds the proof to one of the team's applications, or to a new one. */
function AddToApp({ p, me, onChange }: { p: Proof; me: GetMeResponse; onChange: () => void }) {
  const list = useAsync(() => applications.listApplications({}), [], ["apps"]);
  const { open, setOpen, ref } = useMenu();
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const apps = (list.data?.applications ?? []).filter((a) => a.myRole !== "viewer");
  // The proof's repositories that no application has yet, ticked in the dialog so their
  // next proofs are filed too.
  const free = list.data?.unassignedRepositories ?? [];
  const linked = free.map((r) => r.fullName).filter((name) => p.links.some((l) => l.repository.toLowerCase() === name.toLowerCase()));
  const add = async (app: string) => {
    setOpen(false);
    setBusy(true);
    setError("");
    try {
      await proofs.moveProofs({ ids: [p.id], app });
      onChange();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <div className="more-menu" ref={ref}>
        <button type="button" className="button small" aria-haspopup="menu" aria-expanded={open} disabled={busy || list.loading} onClick={() => setOpen(!open)}>
          {busy ? "Adding…" : "Add to an application"} <span aria-hidden>▾</span>
        </button>
        {open && (
          <div className="more-pop app-pop" role="menu" aria-label="Add to an application">
            {apps.length > 0 && (
              <>
                <div className="app-pop-list">
                  {apps.map((a) => (
                    <button key={a.id} type="button" role="menuitem" className="menu-item" onClick={() => add(a.name)}>
                      {a.name}
                    </button>
                  ))}
                </div>
                <hr />
              </>
            )}
            <button type="button" role="menuitem" className="menu-item" onClick={() => (setOpen(false), setCreating(true))}>
              New application…
            </button>
          </div>
        )}
      </div>
      {(error || list.error) && <p className="error-text">{error || errorMessage(list.error)}</p>}
      {creating &&
        createPortal(
          canManage(me) ? (
            <CreateDialog
              repos={free}
              initial={linked}
              hint="This proof goes in the new application, and so do other proofs without an application from the repositories you tick."
              onClose={() => setCreating(false)}
              onCreated={(a) => (setCreating(false), add(a.name))}
            />
          ) : (
            // Only team admins set up applications; anyone who can move proofs can name a new one.
            <MoveDialog proofs={[p]} onClose={() => setCreating(false)} onDone={() => (setCreating(false), onChange())} />
          ),
          document.body,
        )}
    </>
  );
}
