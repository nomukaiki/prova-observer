import { proofs, date } from "../api";
import { useAsync } from "../useAsync";
import { ago, envLabel, isSensitive, shortSha } from "../format";
import { ErrorBox, Link, Loading, RepoLinks, SensitivityBadge, StatusBadge } from "../components/ui";
import { EvidenceCard } from "../components/Evidence";
import { ProofStatus } from "../gen/prova/v1/proof_pb";
import { DeleteDialog, MoveDialog } from "../components/ProofActions";
import { navigate } from "../router";
import { useEffect, useState } from "react";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

export function ProofDetail({ id, me }: { id: string; me: GetMeResponse }) {
  const res = useAsync(() => proofs.getProof({ id }), [id]);
  const [action, setAction] = useState<"" | "move" | "delete">("");
  // Opening a proof marks it viewed for this person; "Mark as new" undoes it.
  const person = me.kind === "user" || me.kind === "operator";
  const loaded = res.data?.proof;
  useEffect(() => {
    if (person && loaded && !loaded.viewed) proofs.setProofsViewed({ ids: [loaded.id], viewed: true }).catch(() => {});
  }, [person, loaded]);
  const markNew = async () => {
    await proofs.setProofsViewed({ ids: [id], viewed: false });
    navigate("/");
  };
  if (res.error) return <ErrorBox error={res.error} retry={res.reload} />;
  if (!res.data?.proof) return <Loading />;
  const p = res.data.proof;
  const general = p.evidence.filter((e) => e.step === 0 || e.step > p.steps.length);
  const env = p.environment;

  return (
    <article className="proof">
      <div className="crumbs proof-crumbs">
        <Link to="/">Proofs</Link>
        <span aria-hidden>/</span>
        <RepoLinks links={p.links} app={p.app} prTitles />
      </div>
      <header className="proof-head">
        <div className="title-row">
          <h1>{p.title}</h1>
          <div className="title-actions">
            {person && (
              <button className="button small" onClick={markNew} title="Show it as new in the inbox again">
                Mark as new
              </button>
            )}
            <button className="button small" onClick={() => setAction("move")}>
              {p.app ? "Move to app…" : "Add to app…"}
            </button>
            {p.canDelete && (
              <button className="button small" onClick={() => setAction("delete")}>
                Delete…
              </button>
            )}
          </div>
        </div>
        {action === "move" && <MoveDialog proofs={[p]} onClose={() => setAction("")} onDone={() => (setAction(""), res.reload())} />}
        {action === "delete" && <DeleteDialog proofs={[p]} onClose={() => setAction("")} onDone={() => navigate("/")} />}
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
