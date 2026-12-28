import { useEffect, useRef, useState } from "react";
import type { Evidence } from "../gen/prova/v1/evidence_pb";
import { ProofFolder, RegressionResult, type Proof, type RegressionCheckResult } from "../gen/prova/v1/proof_pb";
import { EvidenceCard, isMedia } from "./Evidence";
import { EvidenceKind } from "../gen/prova/v1/evidence_pb";
import { diffImages, type Diff, type Marks } from "../imageDiff";
import { Link } from "./ui";

// Regression checks (ADR 0058): what happened to the application's approved scenarios when the
// agent went through them again for this proof, and the ones it left out.

const outcomes = {
  [RegressionResult.HOLDS]: { cls: "review-approved", icon: "✓", label: "still holds" },
  [RegressionResult.BROKEN]: { cls: "review-rejected", icon: "✕", label: "broken" },
  [RegressionResult.CHANGED]: { cls: "review-changes", icon: "±", label: "changed on purpose" },
} as Record<number, { cls: string; icon: string; label: string }>;

export const brokenChecks = (p: Proof) => p.regression?.results.filter((r) => r.result === RegressionResult.BROKEN).length ?? 0;

/** Whether the proof has something to say about regressions. A proof reviewed without any
 *  result keeps quiet: its reviewer has already decided. */
export const regressionShown = (p: Proof) => !!p.regression && (p.regression.results.length > 0 || !p.review);

export function Regression({ p, onOpen }: { p: Proof; onOpen: (e: Evidence) => void }) {
  const results = p.regression?.results ?? [];
  const left = p.regression?.notChecked ?? [];
  const [highlight, setHighlight] = useHighlight();
  const comparable = results.some((r) => pairs(r, p.evidence).some(([a, b]) => a && b && b.kind !== EvidenceKind.VIDEO));
  return (
    <section className="regression" style={{ "--diff": colours[highlight.colour] } as React.CSSProperties}>
      {comparable && <HighlightBar value={highlight} onChange={setHighlight} />}
      {results.map((r) => (
        <Result key={r.check?.id} r={r} evidence={p.evidence} highlight={highlight.on} onOpen={onOpen} />
      ))}
      {left.length > 0 && (
        <details className="regression-left" open={results.length === 0}>
          <summary>{left.length} not checked</summary>
          <ul>
            {left.map((c) => (
              <li key={c.id}>
                <Link to={`/proofs/${c.id}`}>{c.title}</Link>
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}

function Result({ r, evidence, highlight, onOpen }: { r: RegressionCheckResult; evidence: Evidence[]; highlight: boolean; onOpen: (e: Evidence) => void }) {
  const o = outcomes[r.result];
  const rest = evidence.filter((e) => r.evidenceIds.includes(e.id) && !isMedia(e));
  const shots = pairs(r, evidence);
  const c = r.check;
  if (!c || !o) return null;
  return (
    <article className="regression-result">
      <h2>
        <span className={`badge ${o.cls}`}>
          <span aria-hidden>{o.icon}</span> {o.label}
        </span>
        {c.folder === ProofFolder.DELETED ? <span>{c.title} (deleted)</span> : <Link to={`/proofs/${c.id}`}>{c.title}</Link>}
      </h2>
      {r.note && <p className="regression-note">{r.note}</p>}
      {shots.length > 0 && (
        <div className="regression-compare">
          <h3>Approved</h3>
          <h3>Now</h3>
          {shots.map(([a, b]) => (
            <Pair key={`${a?.id}/${b?.id}`} checkId={c.id} approved={a} now={b} highlight={highlight} onOpen={onOpen} />
          ))}
        </div>
      )}
      {rest.map((e) => (
        <EvidenceCard key={e.id} e={e} />
      ))}
    </article>
  );
}

type Shot = Evidence | undefined;

/** Each approved screenshot with the new one to compare it with: the one with the same title,
 *  otherwise the next in order. */
function pairs(r: RegressionCheckResult, evidence: Evidence[]): [Shot, Shot][] {
  const media = evidence.filter((e) => r.evidenceIds.includes(e.id) && isMedia(e));
  const name = (e: Evidence) => e.title.trim().toLowerCase();
  const out = r.approvedPreviews.map((a): [Shot, Shot] => {
    const i = name(a) ? media.findIndex((e) => name(e) === name(a) && e.kind !== EvidenceKind.VIDEO) : -1;
    return [a, i >= 0 ? media.splice(i, 1)[0] : undefined];
  });
  for (const pair of out) {
    if (pair[1]) continue;
    const i = media.findIndex((e) => e.kind !== EvidenceKind.VIDEO);
    pair[1] = i >= 0 ? media.splice(i, 1)[0] : media.shift();
  }
  return [...out, ...media.map((e): [Shot, Shot] => [undefined, e])];
}

function Pair({ checkId, approved, now, highlight, onOpen }: { checkId: string; approved: Shot; now: Shot; highlight: boolean; onOpen: (e: Evidence) => void }) {
  const box = useRef<HTMLDivElement>(null);
  const video = now?.kind === EvidenceKind.VIDEO;
  const diff = useDiff(box, highlight && !video ? approved : undefined, now);
  const marks = highlight && typeof diff === "object" ? diff : undefined;
  return (
    <>
      <div ref={box}>
        {approved ? (
          <Link to={`/proofs/${checkId}`} className="regression-shot">
            <span className="regression-image">
              <img src={approved.url} alt={approved.title || "Approved screenshot"} loading="lazy" />
              <Highlights m={marks?.approved} />
            </span>
            <span className="small muted">{approved.title}</span>
          </Link>
        ) : (
          <p className="muted small">No screenshot</p>
        )}
      </div>
      <div>
        {now ? (
          <button type="button" className="regression-shot" onClick={() => onOpen(now)}>
            <span className="regression-image">
              {video ? <video src={`${now.url}#t=0.1`} preload="metadata" muted playsInline /> : <img src={now.url} alt={now.title || "Screenshot"} loading="lazy" />}
              <Highlights m={marks?.now} />
            </span>
            <span className="small muted">{now.title}</span>
          </button>
        ) : (
          <p className="muted small">No screenshot</p>
        )}
      </div>
      {highlight && diff && <p className="regression-found small">{summary(diff)}</p>}
    </>
  );
}

function summary(d: Diff | "sizes" | "failed") {
  if (d === "sizes") return "These have different widths, so differences can't be highlighted.";
  if (d === "failed") return "These could not be compared.";
  const n = Math.max(d.approved.count, d.now.count);
  return n === 0 ? "No differences found" : `${n} difference${n === 1 ? "" : "s"} highlighted`;
}

function Highlights({ m }: { m?: Marks }) {
  if (!m?.path) return null;
  return (
    <svg className="regression-marks" viewBox={`0 0 ${m.width} ${m.height}`} preserveAspectRatio="xMinYMin meet" aria-hidden>
      <path className="halo" d={m.path} />
      <path className="mark" d={m.path} />
    </svg>
  );
}

const found = new Map<string, Diff | "sizes">(); // evidence never changes, so a comparison is kept

/** Compares two screenshots once they are near the screen. */
function useDiff(box: React.RefObject<HTMLElement | null>, a: Shot, b: Shot): Diff | "sizes" | "failed" | undefined {
  const key = a && b ? `${a.id}/${b.id}` : "";
  const urls = useRef<[string, string]>(["", ""]);
  urls.current = [a?.url ?? "", b?.url ?? ""];
  const [failed, setFailed] = useState("");
  const [, redraw] = useState(0);
  useEffect(() => {
    if (!key || !box.current || found.has(key)) return;
    let live = true;
    const seen = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) return;
        seen.disconnect();
        diffImages(...urls.current).then(
          (d) => (found.set(key, d ?? "sizes"), live && redraw((n) => n + 1)),
          () => live && setFailed(key),
        );
      },
      { rootMargin: "400px" },
    );
    seen.observe(box.current);
    return () => {
      live = false;
      seen.disconnect();
    };
  }, [key, box]);
  if (!key) return undefined;
  return found.get(key) ?? (failed === key ? "failed" : undefined);
}

// Far apart in hue and lightness, so at least one stands out on any screenshot.
const colours = { Pink: "#e6007e", Orange: "#ff7a00", Yellow: "#ffd500", Green: "#00a651", Blue: "#0a6cff" };
type Colour = keyof typeof colours;
type Highlight = { on: boolean; colour: Colour };
const HIGHLIGHT_KEY = "prova.regression.highlight";

/** Whether differences are highlighted and in which colour, remembered in this browser. */
function useHighlight(): [Highlight, (h: Highlight) => void] {
  const [value, setValue] = useState<Highlight>(() => {
    try {
      const v = JSON.parse(localStorage.getItem(HIGHLIGHT_KEY) ?? "{}");
      return { on: v.on !== false, colour: Object.hasOwn(colours, v.colour) ? v.colour : "Pink" };
    } catch {
      return { on: true, colour: "Pink" };
    }
  });
  return [
    value,
    (h) => {
      setValue(h);
      try {
        localStorage.setItem(HIGHLIGHT_KEY, JSON.stringify(h));
      } catch {
        /* private mode: the choice lasts until the page closes */
      }
    },
  ];
}

function HighlightBar({ value, onChange }: { value: Highlight; onChange: (h: Highlight) => void }) {
  return (
    <div className="regression-bar">
      <label>
        <input type="checkbox" role="switch" className="switch" checked={value.on} onChange={(e) => onChange({ ...value, on: e.target.checked })} />
        Highlight differences
      </label>
      {value.on && (
        <div role="radiogroup" aria-label="Highlight colour" className="regression-colours">
          {(Object.keys(colours) as Colour[]).map((c) => (
            <input key={c} type="radio" name="highlight-colour" aria-label={c} title={c} style={{ background: colours[c] }} checked={value.colour === c} onChange={() => onChange({ ...value, colour: c })} />
          ))}
        </div>
      )}
    </div>
  );
}
