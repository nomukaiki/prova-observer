import type { Evidence } from "../gen/prova/v1/evidence_pb";
import { ProofFolder, RegressionResult, type Proof, type RegressionCheckResult } from "../gen/prova/v1/proof_pb";
import { EvidenceCard, isMedia } from "./Evidence";
import { EvidenceKind } from "../gen/prova/v1/evidence_pb";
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
  return (
    <section className="regression">
      {results.map((r) => (
        <Result key={r.check?.id} r={r} evidence={p.evidence} onOpen={onOpen} />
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

function Result({ r, evidence, onOpen }: { r: RegressionCheckResult; evidence: Evidence[]; onOpen: (e: Evidence) => void }) {
  const o = outcomes[r.result];
  const now = evidence.filter((e) => r.evidenceIds.includes(e.id));
  const media = now.filter(isMedia);
  const rest = now.filter((e) => !isMedia(e));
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
      {(media.length > 0 || r.approvedPreviews.length > 0) && (
        <div className="regression-compare">
          <div>
            <h3>Approved</h3>
            {r.approvedPreviews.map((e) => (
              <Link key={e.id} to={`/proofs/${c.id}`} className="regression-shot">
                <img src={e.url} alt={e.title || "Approved screenshot"} loading="lazy" />
                <span className="small muted">{e.title}</span>
              </Link>
            ))}
            {r.approvedPreviews.length === 0 && <p className="muted small">No screenshots</p>}
          </div>
          <div>
            <h3>Now</h3>
            {media.map((e) => (
              <button key={e.id} type="button" className="regression-shot" onClick={() => onOpen(e)}>
                {e.kind === EvidenceKind.VIDEO ? <video src={`${e.url}#t=0.1`} preload="metadata" muted playsInline /> : <img src={e.url} alt={e.title || "Screenshot"} loading="lazy" />}
                <span className="small muted">{e.title}</span>
              </button>
            ))}
            {media.length === 0 && <p className="muted small">No screenshots</p>}
          </div>
        </div>
      )}
      {rest.map((e) => (
        <EvidenceCard key={e.id} e={e} />
      ))}
    </article>
  );
}
