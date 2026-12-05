import { proofs, date } from "../api";
import { useAsync } from "../useAsync";
import { ago, envLabel, isSensitive, shortSha } from "../format";
import { ErrorBox, Link, Loading, SensitivityBadge, StatusBadge } from "../components/ui";
import { EvidenceCard } from "../components/Evidence";
import { ProofStatus } from "../gen/prova/v1/proof_pb";

export function ProofDetail({ id }: { id: string }) {
  const res = useAsync(() => proofs.getProof({ id }), [id]);
  if (res.error) return <ErrorBox error={res.error} retry={res.reload} />;
  if (!res.data?.proof) return <Loading />;
  const p = res.data.proof;
  const general = p.evidence.filter((e) => e.step === 0 || e.step > p.steps.length);
  const env = p.environment;

  return (
    <article className="proof">
      <div className="crumbs">
        <Link to="/">Proofs</Link>
        {p.links.map((l) => (
          <span key={`${l.repository}#${l.pullRequestNumber}`}>
            {" / "}
            <Link to={`/pulls/${l.repository}/${l.pullRequestNumber}`}>
              {l.repository}#{l.pullRequestNumber}
            </Link>
          </span>
        ))}
      </div>
      <header className="proof-head">
        <h1>{p.title}</h1>
        <div className="meta">
          <StatusBadge status={p.status} />
          <SensitivityBadge sensitivity={p.sensitivity} />
          {env && env.kind !== 0 && (
            <span className="pill">
              {envLabel[env.kind]}
              {env.label && ` · ${env.label}`}
            </span>
          )}
          {env?.url && (
            <a href={env.url} target="_blank" rel="noreferrer">
              {env.url} ↗
            </a>
          )}
          {p.commitSha && <code>{shortSha(p.commitSha)}</code>}
          <span className="muted">
            by {p.author?.displayName} · {ago(date(p.updateTime))}
          </span>
        </div>
      </header>

      {isSensitive(p.sensitivity) && p.evidence.length > 0 && (
        <div className="banner warn">Some evidence is not flagged as synthetic data and may contain real user or customer data. Handle it accordingly.</div>
      )}

      {p.summary && <p className="summary">{p.summary}</p>}

      <section className="grid2">
        {p.preconditions && (
          <div className="card">
            <h3>Preconditions</h3>
            <p className="pre">{p.preconditions}</p>
          </div>
        )}
        {(p.expectedResult || p.actualResult) && (
          <div className="card">
            <h3>Expected</h3>
            <p className="pre">{p.expectedResult || "—"}</p>
            <h3>Actual</h3>
            <p className={`pre ${p.status === ProofStatus.FAILED ? "bad" : ""}`}>{p.actualResult || "—"}</p>
          </div>
        )}
      </section>

      {p.steps.length > 0 && (
        <section>
          <h2>Steps</h2>
          <ol className="steps">
            {p.steps.map((s, i) => (
              <li key={i} className="step">
                <div className="step-head">
                  <span className="step-n">{i + 1}</span>
                  <span className="strong">{s.action}</span>
                  {s.status !== 0 && <StatusBadge status={s.status} />}
                </div>
                {(s.expected || s.actual) && (
                  <dl className="step-io">
                    {s.expected && (
                      <>
                        <dt>Expected</dt>
                        <dd>{s.expected}</dd>
                      </>
                    )}
                    {s.actual && (
                      <>
                        <dt>Actual</dt>
                        <dd>{s.actual}</dd>
                      </>
                    )}
                  </dl>
                )}
                <div className="evidence-list">
                  {p.evidence
                    .filter((e) => e.step === i + 1)
                    .map((e) => (
                      <EvidenceCard key={e.id} e={e} />
                    ))}
                </div>
              </li>
            ))}
          </ol>
        </section>
      )}

      {general.length > 0 && (
        <section>
          <h2>{p.steps.length ? "More evidence" : "Evidence"}</h2>
          <div className="evidence-list">
            {general.map((e) => (
              <EvidenceCard key={e.id} e={e} />
            ))}
          </div>
        </section>
      )}
      {p.evidence.length === 0 && <p className="muted">No evidence attached yet.</p>}
    </article>
  );
}
