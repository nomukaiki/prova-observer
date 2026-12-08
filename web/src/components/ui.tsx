import { useEffect, useRef, useState, type ReactNode } from "react";
import { ProofStatus, type ProofLink, type Sensitivity } from "../gen/prova/v1/proof_pb";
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

/** The ready tick: a filled circle with the brand's check, used when something is set up. */
export function DoneMark() {
  return (
    <span className="done-mark" aria-hidden>
      <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
        <path d="M3.5 8.5l3 3 6-7" />
      </svg>
    </span>
  );
}

function useCopy(value: string) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard.writeText(value);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };
  return [copied, copy] as const;
}

function CopyButton({ value }: { value: string }) {
  const [copied, copy] = useCopy(value);
  return (
    <button type="button" className="icon-button" onClick={copy} title="Copy to clipboard">
      {copied ? "Copied" : <CopyIcon />}
    </button>
  );
}

/** A value with a copy button inside its box. */
export function CopyField({ label, value, multiline }: { label: string; value: string; multiline?: boolean }) {
  return (
    <div className="copy-field">
      <span className="label">{label}</span>
      <div className={`copy-box ${multiline ? "multi" : ""}`}>
        {multiline ? <pre>{value}</pre> : <code>{value}</code>}
        <CopyButton value={value} />
      </div>
    </div>
  );
}

/** A secret shown masked, like an API key field: only its prefix is visible, and Copy copies all of it. */
export function SecretField({ label, value }: { label: string; value: string }) {
  const [shown, setShown] = useState(false);
  // Keep the readable kind prefix (prova_agt_) and a few characters of the public id.
  const kind = value.indexOf("_", value.indexOf("_") + 1) + 1;
  const masked = value.slice(0, Math.min(kind + 4, value.length, 14)) + "•".repeat(12);
  return (
    <div className="copy-field secret-field">
      <span className="label">{label}</span>
      <div className="copy-box">
        <code aria-label={shown ? undefined : `${label}, hidden`}>{shown ? value : masked}</code>
        <button type="button" className="icon-button" onClick={() => setShown(!shown)} aria-pressed={shown} title={shown ? "Hide" : "Show"}>
          {shown ? "Hide" : "Show"}
        </button>
        <CopyButton value={value} />
      </div>
    </div>
  );
}

function CopyIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" aria-label="Copy">
      <rect x="5.5" y="5.5" width="8" height="8" rx="1.5" />
      <path d="M10.5 3.5v-.5A1.5 1.5 0 0 0 9 1.5H3A1.5 1.5 0 0 0 1.5 3v6A1.5 1.5 0 0 0 3 10.5h.5" />
    </svg>
  );
}

export function Dialog({ title, onClose, children, done, wide }: { title: string; onClose: () => void; children: ReactNode; done?: boolean; wide?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    d?.showModal();
    return () => d?.close();
  }, []);
  return (
    <dialog ref={ref} className={`dialog ${wide ? "wide" : ""}`} onClose={onClose} onCancel={onClose}>
      <div className="dialog-head">
        <h2>
          {done && <DoneMark />}
          {title}
        </h2>
        <button className="link" onClick={onClose} aria-label="Close">
          ✕
        </button>
      </div>
      {children}
    </dialog>
  );
}

/** Repository (and pull request) labels of a proof, grouped by repository. The repository
 * filters the proofs list; each pull request opens its page. */
export function RepoLinks({ links, app, prTitles = false, hideNone = false }: { links: ProofLink[]; app?: string; prTitles?: boolean; hideNone?: boolean }) {
  const appLabel = app ? (
    <a href={`/?app=${encodeURIComponent(app)}`} onClick={linkTo(`/?app=${encodeURIComponent(app)}`)} className="app-label" title={`Proofs of the ${app} app`}>
      {app}
    </a>
  ) : null;
  const byRepo = new Map<string, ProofLink[]>();
  for (const l of links) byRepo.set(l.repository, [...(byRepo.get(l.repository) ?? []), l]);
  if (byRepo.size === 0)
    return (
      <span className="repo-links">
        {!hideNone && <span className="repo-none">No repository</span>}
        {appLabel}
      </span>
    );
  return (
    <span className="repo-links">
      {[...byRepo].map(([repo, ls]) => {
        const slash = repo.indexOf("/");
        return (
          <span className="repo-line" key={repo}>
            <a href={`/?repo=${repo}`} onClick={linkTo(`/?repo=${repo}`)} className="repo" title={`Proofs in ${repo}`}>
              <RepoIcon />
              <span>
                {slash > 0 && <span className="repo-owner">{repo.slice(0, slash + 1)}</span>}
                <span className="repo-name">{repo.slice(slash + 1)}</span>
              </span>
            </a>
            {ls
              .filter((l) => l.pullRequestNumber > 0)
              .map((l) => (
                <a
                  key={l.pullRequestNumber}
                  href={`/pulls/${repo}/${l.pullRequestNumber}`}
                  onClick={linkTo(`/pulls/${repo}/${l.pullRequestNumber}`)}
                  className="repo-pr"
                  title={l.pullRequestTitle || undefined}
                >
                  #{l.pullRequestNumber}
                  {prTitles && l.pullRequestTitle && <span className="repo-pr-title"> {l.pullRequestTitle}</span>}
                </a>
              ))}
          </span>
        );
      })}
      {appLabel}
    </span>
  );
}

function RepoIcon() {
  return (
    <svg className="repo-icon" viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" aria-hidden>
      <path d="M3.5 12.5v-9a1.5 1.5 0 0 1 1.5-1.5h7.5v9H5a1.5 1.5 0 0 0-1.5 1.5Zm0 0A1.5 1.5 0 0 0 5 14h1.5M9.5 14h3v-3" />
    </svg>
  );
}
