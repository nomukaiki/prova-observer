import { useEffect, useState } from "react";

// History-API router: proof links in PR comments (/proofs/<id>) open directly.

const listeners = new Set<() => void>();

export function navigate(path: string, replace = false) {
  if (path === window.location.pathname + window.location.search) return;
  // A new release is out: load the page from the server instead, so the new code runs.
  if (stale) {
    if (replace) window.location.replace(path);
    else window.location.assign(path);
    return;
  }
  if (replace) window.history.replaceState(window.history.state, "", path);
  else window.history.pushState({ from: listFrom() }, "", path);
  listeners.forEach((l) => l());
  window.scrollTo(0, 0);
}

const here = () => window.location.pathname + window.location.search;
const isProofPage = (path: string) => /^\/proofs\/[^/?]+/.test(path);

/** The list the person came from: the page before this one, or, from one proof to another
 * (an earlier or later version), the list the first proof was opened from. */
function listFrom(): string {
  const prev = (window.history.state as { from?: string } | null)?.from;
  return isProofPage(here()) && prev ? prev : here();
}

/** The in-app page this one was opened from, such as an app's Ready list; undefined when
 * the page was opened directly (a link from GitHub, a new tab). */
export function cameFrom(): string | undefined {
  const from = (window.history.state as { from?: string } | null)?.from;
  return from && from.startsWith("/") && !isProofPage(from) ? from : undefined;
}

export function useLocation(): { parts: string[]; query: URLSearchParams } {
  const read = () => ({
    parts: window.location.pathname.split("/").filter(Boolean).map(decodeURIComponent),
    query: new URLSearchParams(window.location.search),
  });
  const [loc, setLoc] = useState(read);
  useEffect(() => {
    const on = () => setLoc(read());
    listeners.add(on);
    window.addEventListener("popstate", on);
    return () => {
      listeners.delete(on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  return loc;
}

/** onClick handler for in-app links that keeps modifier-clicks working. */
export function linkTo(path: string) {
  return (e: React.MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    navigate(path);
  };
}

// New releases in open tabs. The UI is one page whose script name carries a content hash,
// so a tab opened before a release keeps running the old code however long it stays open.
// Every few minutes, and when the tab comes back into view, compare the script that
// index.html names now with the one this tab loaded. Once they differ, the next in-app link
// loads the page from the server, and a tab that comes back into view reloads unless the
// person is typing or has a dialog open.

let stale = false;
let lastCheck = 0;
const CHECK_EVERY = 5 * 60_000;

function loadedScript(): string | null {
  const s = document.querySelector<HTMLScriptElement>('script[type="module"][src*="/assets/"]');
  return s ? new URL(s.src, window.location.href).pathname : null;
}

/** The script that index.html names, or null when it can't tell (offline, signed out, …). */
async function latestScript(): Promise<string | null> {
  const res = await fetch("/", { cache: "no-store", credentials: "same-origin" });
  if (!res.ok) return null;
  const m = (await res.text()).match(/<script[^>]+type="module"[^>]+src="([^"]*\/assets\/[^"]+\.js)"/);
  return m ? new URL(m[1], window.location.href).pathname : null;
}

function busy(): boolean {
  if (document.querySelector("dialog[open]")) return true;
  const a = document.activeElement;
  return !!a && (a.tagName === "INPUT" || a.tagName === "TEXTAREA" || a.tagName === "SELECT" || (a as HTMLElement).isContentEditable);
}

async function checkRelease() {
  const mine = loadedScript();
  if (!mine || stale || Date.now() - lastCheck < 60_000) return;
  lastCheck = Date.now();
  try {
    const latest = await latestScript();
    if (latest && latest !== mine) stale = true;
  } catch {
    // Offline or a deploy in progress: try again later.
  }
}

export function watchReleases() {
  if (!loadedScript()) return; // Vite dev server: no hashed bundle.
  window.setInterval(() => document.visibilityState === "visible" && checkRelease(), CHECK_EVERY);
  document.addEventListener("visibilitychange", async () => {
    if (document.visibilityState !== "visible") return;
    await checkRelease();
    if (stale && !busy()) window.location.reload();
  });
}
