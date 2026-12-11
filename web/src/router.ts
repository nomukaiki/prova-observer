import { useEffect, useState } from "react";

// History-API router: proof links in PR comments (/proofs/<id>) open directly.

const listeners = new Set<() => void>();

export function navigate(path: string, replace = false) {
  if (path === window.location.pathname + window.location.search) return;
  if (replace) window.history.replaceState(null, "", path);
  else window.history.pushState(null, "", path);
  listeners.forEach((l) => l());
  window.scrollTo(0, 0);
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
