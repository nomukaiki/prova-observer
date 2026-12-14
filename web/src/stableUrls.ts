import type { Evidence } from "./gen/prova/v1/evidence_pb";

/** Evidence links are signed and minted afresh on every read of a proof (pkg/api/blobs.go),
 *  so each live reload used to hand every screenshot a new src: the browser fetched the
 *  image again, the page re-laid out and the viewer re-placed its zoom. A link already on
 *  screen is kept while it has this long left. */
const MARGIN_MS = 2 * 60 * 1000;

const kept = new Map<string, string>();

function expiry(url: string): number {
  try {
    const exp = Number(new URL(url, window.location.origin).searchParams.get("exp"));
    return Number.isFinite(exp) && exp > 0 ? exp * 1000 : 0;
  } catch {
    return 0;
  }
}

/** The link to show for an evidence item: the one shown before, unless it is about to expire. */
export function stableUrl(id: string, url: string, now = Date.now()): string {
  if (!url) return url;
  const prev = kept.get(id);
  if (prev && prev !== url && expiry(prev) - now > MARGIN_MS) return prev;
  kept.set(id, url);
  return url;
}

/** Keeps the links of a proof's evidence stable across reloads (see stableUrl). */
export function keepEvidenceUrls(items: Evidence[] | undefined): void {
  for (const e of items ?? []) e.url = stableUrl(e.id, e.url);
}
