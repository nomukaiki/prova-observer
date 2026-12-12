// Live updates (ADR 0025): one EventSource per tab on /api/events tells pages which kinds of
// data changed in the team, and pages reload what they show. Events carry topics only; data
// always comes from the regular API.

/** Kinds of data a page can follow. */
export type Topic = "proofs" | "comments" | "pulls" | "apps" | "agents";

type Listener = { topics: Topic[]; fn: () => void; pending: boolean; timer?: number };

const listeners = new Set<Listener>();
let source: EventSource | undefined;
let connectedOnce = false;
let retry = 0;
let retryTimer: number | undefined;

/** Hidden tabs reload when they are shown again, not on every change. */
const debounceMs = 250;

function fire(l: Listener) {
  if (document.visibilityState !== "visible") {
    l.pending = true;
    return;
  }
  l.pending = false;
  window.clearTimeout(l.timer);
  l.timer = window.setTimeout(() => l.fn(), debounceMs);
}

function dispatch(topics: string[]) {
  const all = topics.includes("*");
  for (const l of listeners) if (all || l.topics.some((t) => topics.includes(t))) fire(l);
}

function connect() {
  if (source || typeof EventSource === "undefined") return;
  const es = new EventSource("/api/events");
  source = es;
  es.addEventListener("hello", () => {
    retry = 0;
    // A reconnection may have missed changes: everything reloads.
    if (connectedOnce) dispatch(["*"]);
    connectedOnce = true;
  });
  es.addEventListener("change", (e) => {
    try {
      const { topics } = JSON.parse((e as MessageEvent<string>).data) as { topics?: string[] };
      if (Array.isArray(topics)) dispatch(topics);
    } catch {
      // ignore malformed events
    }
  });
  es.onerror = () => {
    // EventSource retries network errors itself, but gives up on an HTTP error (a 502 while
    // the server restarts, 401 after the session ends). Try again later, slower each time.
    if (es.readyState !== EventSource.CLOSED) return;
    es.close();
    source = undefined;
    if (!listeners.size) return;
    const wait = Math.min(60_000, 2_000 * 2 ** retry++);
    window.clearTimeout(retryTimer);
    retryTimer = window.setTimeout(connect, wait);
  };
}

function disconnect() {
  window.clearTimeout(retryTimer);
  source?.close();
  source = undefined;
}

document.addEventListener("visibilitychange", () => {
  if (document.visibilityState !== "visible") return;
  for (const l of listeners) if (l.pending) fire(l);
});

/** Calls fn (debounced) whenever one of topics changes; returns the unsubscribe function. */
export function subscribe(topics: Topic[], fn: () => void): () => void {
  const l: Listener = { topics, fn, pending: false };
  listeners.add(l);
  connect();
  return () => {
    window.clearTimeout(l.timer);
    listeners.delete(l);
    if (!listeners.size) {
      // Keep the stream for a moment: navigating unsubscribes one page before the next subscribes.
      window.setTimeout(() => !listeners.size && disconnect(), 5_000);
    }
  };
}
