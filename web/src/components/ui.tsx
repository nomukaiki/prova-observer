import { useEffect, useRef, useState, type ReactNode } from "react";
import { ProofStatus, type ProofLink, type Sensitivity } from "../gen/prova/v1/proof_pb";
import { statusLabel, isSensitive } from "../format";
import { errorMessage, signInPath } from "../api";
import { linkTo } from "../router";
import { usePage } from "../analytics";
import { copyText } from "../clipboard";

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

export function Link({ to, children, className, title }: { to: string; children: ReactNode; className?: string; title?: string }) {
  return (
    <a href={to} onClick={linkTo(to)} className={className} title={title}>
      {children}
    </a>
  );
}

export function Loading() {
  return <p className="muted">Loading…</p>;
}

function SignIn({ path }: { path: string }) {
  usePage("Sign in to a team");
  const back = encodeURIComponent(window.location.pathname + window.location.search);
  return (
    <div className="card center">
      <h2>Sign in to Prova</h2>
      <p className="muted">Proofs and their evidence are only visible to members of this team.</p>
      <a className="button primary" href={`${path}?return=${back}`}>
        Sign in
      </a>
    </div>
  );
}

export function ErrorBox({ error, retry }: { error: unknown; retry?: () => void }) {
  const signIn = signInPath(error);
  if (signIn) return <SignIn path={signIn} />;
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
    if (!(await copyText(value))) return;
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
export function CopyField({ label, value, multiline, primary }: { label: string; value: string; multiline?: boolean; primary?: string }) {
  return (
    <div className="copy-field">
      {primary ? (
        <div className="copy-field-head">
          <span className="label">{label}</span>
          <CopyTextButton value={value} label={primary} />
        </div>
      ) : (
        <span className="label">{label}</span>
      )}
      <div className={`copy-box ${multiline ? "multi" : ""}`}>
        {multiline ? <pre>{value}</pre> : <code>{value}</code>}
        {!primary && <CopyButton value={value} />}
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

/** A primary button that copies value and says so for a moment. */
function CopyTextButton({ value, label }: { value: string; label: string }) {
  const [copied, copy] = useCopy(value);
  return (
    <button type="button" className="button small primary" onClick={copy}>
      {copied ? "Copied" : label}
    </button>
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

const FIELDS = "input:not([type=hidden]):not([type=checkbox]):not([type=radio]):not([disabled]):not([readonly]), textarea:not([disabled]):not([readonly]), select:not([disabled])";

/** Opens a modal dialog with focus on its first visible field, or on the dialog itself when it
 * has none or `fields` is false (a viewer whose keys act on the whole dialog). showModal() alone focuses the first focusable element, usually the Close button,
 * which then shows a focus ring; and React's autoFocus doesn't set the attribute showModal()
 * looks for. Keyboard users still Tab from there to every control, and Escape closes. The
 * dialog needs tabIndex={-1} so it can take focus. */
export function openModal(d: HTMLDialogElement | null, fields = true) {
  if (!d || d.open) return;
  d.showModal();
  const field = fields ? [...d.querySelectorAll<HTMLElement>(FIELDS)].find((f) => f.getClientRects().length > 0) : undefined;
  (field ?? d).focus({ preventScroll: true });
}

/** On phones the on-screen keyboard shrinks only the visual viewport, so a dialog centred in
 * the page ends up behind it. While the keyboard is open, this sits the dialog just above
 * it, inside what the person can see, and lets it scroll if it is taller than that. With
 * the keyboard closed (or the page pinch-zoomed) the dialog keeps its usual place. */
export function keepAboveKeyboard(d: HTMLDialogElement | null): () => void {
  const vv = window.visualViewport;
  if (!d || !vv) return () => {};
  const gap = 8;
  const reset = () => {
    for (const p of ["top", "bottom", "margin-top", "margin-bottom", "max-height", "overflow-y"]) d.style.removeProperty(p);
  };
  const fit = () => {
    const layout = document.documentElement.clientHeight;
    const keyboard = layout - vv.height > 80 && vv.scale < 1.01;
    if (!keyboard) return reset();
    const room = vv.height - 2 * gap;
    d.style.maxHeight = `${room}px`;
    d.style.overflowY = "auto";
    d.style.marginTop = "0";
    d.style.marginBottom = "0";
    d.style.bottom = "auto";
    const h = Math.min(d.offsetHeight, room);
    d.style.top = `${vv.offsetTop + vv.height - gap - h}px`;
  };
  fit();
  vv.addEventListener("resize", fit);
  vv.addEventListener("scroll", fit);
  const ro = new ResizeObserver(fit);
  ro.observe(d);
  return () => {
    vv.removeEventListener("resize", fit);
    vv.removeEventListener("scroll", fit);
    ro.disconnect();
    reset();
  };
}

export function Dialog({ title, onClose, children, done, wide }: { title: string; onClose: () => void; children: ReactNode; done?: boolean; wide?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    openModal(d);
    const unfit = keepAboveKeyboard(d);
    return () => {
      unfit();
      d?.close();
    };
  }, []);
  return (
    <dialog ref={ref} tabIndex={-1} className={`dialog ${wide ? "wide" : ""}`} onClose={onClose} onCancel={onClose}>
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

/** The application a proof belongs to, linking to its page. */
export function AppLabel({ app }: { app: string }) {
  if (!app) return <span className="repo-none">No app</span>;
  return (
    <Link to={`/apps/${encodeURIComponent(app)}`} className="app-label" title={`Open the ${app} application`}>
      {app}
    </Link>
  );
}

/** Repository (and pull request) labels of a proof, grouped by repository. Both open on
 * GitHub, in a new tab. */
export function RepoLinks({ links, prTitles = false }: { links: ProofLink[]; prTitles?: boolean }) {
  const byRepo = new Map<string, ProofLink[]>();
  for (const l of links) byRepo.set(l.repository, [...(byRepo.get(l.repository) ?? []), l]);
  if (byRepo.size === 0)
    return (
      <span className="repo-links">
        <span className="repo-none">No repository</span>
      </span>
    );
  return (
    <span className="repo-links">
      {[...byRepo].map(([repo, ls]) => {
        const slash = repo.indexOf("/");
        return (
          <span className="repo-line" key={repo}>
            <a href={`https://github.com/${repo}`} target="_blank" rel="noreferrer" className="repo" title={`Open ${repo} on GitHub`}>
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
                  href={l.pullRequestUrl || `https://github.com/${repo}/pull/${l.pullRequestNumber}`}
                  target="_blank"
                  rel="noreferrer"
                  className="repo-pr"
                  title={`Open on GitHub${l.pullRequestTitle ? `: ${l.pullRequestTitle}` : ""}`}
                >
                  #{l.pullRequestNumber}
                  {prTitles && l.pullRequestTitle && <span className="repo-pr-title"> {l.pullRequestTitle}</span>}
                  <PRState state={l.pullRequestState} />
                </a>
              ))}
          </span>
        );
      })}
    </span>
  );
}

const prStateTitle: Record<string, string> = {
  open: "Pull request open",
  draft: "Pull request is a draft",
  merged: "Pull request merged",
  closed: "Pull request closed without merging",
};

/** A pull request's state (open, draft, merged, closed) as a small outlined label, so it
 * reads apart from the filled proof status badges. Nothing until GitHub has been asked. */
export function PRState({ state }: { state: string }) {
  if (!prStateTitle[state]) return null;
  return (
    <span className={`pr-state pr-${state}`} title={prStateTitle[state]}>
      <PRStateIcon state={state} />
      {state}
    </span>
  );
}

function PRStateIcon({ state }: { state: string }) {
  const common = { width: 11, height: 11, viewBox: "0 0 16 16", fill: "none", stroke: "currentColor", strokeWidth: 1.8, strokeLinecap: "round" as const, "aria-hidden": true };
  if (state === "merged")
    return (
      <svg {...common}>
        <circle cx="4.5" cy="3.5" r="1.8" />
        <circle cx="4.5" cy="12.5" r="1.8" />
        <circle cx="11.5" cy="8.5" r="1.8" />
        <path d="M4.5 5.3v5.4M4.5 5.5c0 2.5 2.5 3 5.2 3" />
      </svg>
    );
  if (state === "closed")
    return (
      <svg {...common}>
        <circle cx="4.5" cy="3.5" r="1.8" />
        <circle cx="4.5" cy="12.5" r="1.8" />
        <path d="M4.5 5.3v5.4M10 3l3.5 3.5M13.5 3L10 6.5" />
      </svg>
    );
  return (
    <svg {...common} strokeDasharray={state === "draft" ? "2 2" : undefined}>
      <circle cx="4.5" cy="3.5" r="1.8" />
      <circle cx="4.5" cy="12.5" r="1.8" />
      <circle cx="11.5" cy="12.5" r="1.8" />
      <path d="M4.5 5.3v5.4M11.5 10.7V6.5a2 2 0 0 0-2-2H8" />
    </svg>
  );
}

function RepoIcon() {
  return (
    <svg className="repo-icon" viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" aria-hidden>
      <path d="M3.5 12.5v-9a1.5 1.5 0 0 1 1.5-1.5h7.5v9H5a1.5 1.5 0 0 0-1.5 1.5Zm0 0A1.5 1.5 0 0 0 5 14h1.5M9.5 14h3v-3" />
    </svg>
  );
}

/** Move to another folder or app: a folder with an arrow into it. */
export function MoveIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M1.75 4.25v8a1.25 1.25 0 0 0 1.25 1.25h10a1.25 1.25 0 0 0 1.25-1.25v-6.5A1.25 1.25 0 0 0 13 4.5H8L6.5 2.75H3a1.25 1.25 0 0 0-1.25 1.25z" />
      <path d="M6 9h4.5M8.75 7.25 10.5 9l-1.75 1.75" />
    </svg>
  );
}

/** Delete: a trash can. */
export function TrashIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M2.5 4h11M6.5 4V2.75h3V4M4 4l.6 8.9a1.25 1.25 0 0 0 1.25 1.1h4.3a1.25 1.25 0 0 0 1.25-1.1L12 4M6.75 6.75v4.5M9.25 6.75v4.5" />
    </svg>
  );
}

/** An application: a grid of four tiles, as on the Applications page. */
export function AppIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" aria-hidden>
      <rect x="2" y="2" width="5" height="5" rx="1" />
      <rect x="9" y="2" width="5" height="5" rx="1" />
      <rect x="2" y="9" width="5" height="5" rx="1" />
      <rect x="9" y="9" width="5" height="5" rx="1" />
    </svg>
  );
}

/** A menu that opens under its button: focus goes to its first item, and a click outside
 * or Escape closes it. Put ref on the element that holds the button and the menu. */
export function useMenu() {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent | KeyboardEvent) => {
      if (e instanceof KeyboardEvent ? e.key === "Escape" : !ref.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    ref.current?.querySelector<HTMLButtonElement>("[role=menuitem]")?.focus();
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);
  return { open, setOpen, ref };
}
