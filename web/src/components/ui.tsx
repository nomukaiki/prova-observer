import { useEffect, useRef, useState, type ReactNode } from "react";
import { ProofStatus, type Sensitivity } from "../gen/prova/v1/proof_pb";
import { statusLabel, isSensitive } from "../format";
import { errorMessage, signInPath } from "../api";
import { linkTo } from "../router";

const statusIcon: Record<string, string> = { passed: "✓", failed: "✕", blocked: "⦸", draft: "○" };

export function StatusBadge({ status }: { status: ProofStatus }) {
  const s = statusLabel[status];
  return (
    <span className={`badge status-${s}`}>
      <span aria-hidden>{statusIcon[s]}</span> {s}
    </span>
  );
}

export function SensitivityBadge({ sensitivity }: { sensitivity: Sensitivity }) {
  return isSensitive(sensitivity) ? (
    <span className="badge sensitive" title="At least one evidence item is not flagged as synthetic data">
      possibly sensitive
    </span>
  ) : (
    <span className="badge synthetic" title="All evidence is flagged as synthetic data">
      synthetic data
    </span>
  );
}

export function Link({ to, children, className }: { to: string; children: ReactNode; className?: string }) {
  return (
    <a href={to} onClick={linkTo(to)} className={className}>
      {children}
    </a>
  );
}

export function Loading() {
  return <p className="muted">Loading…</p>;
}

export function ErrorBox({ error, retry }: { error: unknown; retry?: () => void }) {
  const signIn = signInPath(error);
  if (signIn) {
    const back = encodeURIComponent(window.location.pathname + window.location.search);
    return (
      <div className="card center">
        <h2>Sign in to Prova</h2>
        <p className="muted">Proofs and their evidence are only visible to members of this team.</p>
        <a className="button primary" href={`${signIn}?return=${back}`}>
          Sign in
        </a>
      </div>
    );
  }
  return (
    <div className="card error" role="alert">
      <strong>Something went wrong.</strong> {errorMessage(error)}{" "}
      {retry && (
        <button className="link" onClick={retry}>
          Try again
        </button>
      )}
    </div>
  );
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="card empty">
      <h3>{title}</h3>
      {children}
    </div>
  );
}

export function CopyField({ label, value, multiline, secret }: { label: string; value: string; multiline?: boolean; secret?: boolean }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard.writeText(value);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  return (
    <div className="copy-field">
      <div className="copy-head">
        <span className="label">{label}</span>
        <button className="button small" onClick={copy}>
          {copied ? "Copied" : "Copy"}
        </button>
      </div>
      {multiline ? <pre className={secret ? "secret" : ""}>{value}</pre> : <code className={secret ? "secret" : ""}>{value}</code>}
    </div>
  );
}

export function Dialog({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    d?.showModal();
    return () => d?.close();
  }, []);
  return (
    <dialog ref={ref} className="dialog" onClose={onClose} onCancel={onClose}>
      <div className="dialog-head">
        <h2>{title}</h2>
        <button className="link" onClick={onClose} aria-label="Close">
          ✕
        </button>
      </div>
      {children}
    </dialog>
  );
}
