import type { Proof } from "../gen/prova/v1/proof_pb";
import { date } from "../api";
import { ago, envLabel } from "../format";
import { Link, RepoLinks, SensitivityBadge, StatusBadge } from "./ui";

export function ProofTable({ proofs, showLinks = true }: { proofs: Proof[]; showLinks?: boolean }) {
  return (
    <div className="card flush">
      <table className="table stack">
        <thead>
          <tr>
            <th>Status</th>
            <th>Proof</th>
            <th>Ran in</th>
            <th className="num">Evidence</th>
            <th>Data</th>
            <th>Updated</th>
          </tr>
        </thead>
        <tbody>
          {proofs.map((p) => (
            <tr key={p.id}>
              <td>
                <StatusBadge status={p.status} />
              </td>
              <td className="primary">
                {showLinks && (
                  <div className="small">
                    <RepoLinks links={p.links} app={p.app} />
                  </div>
                )}
                <Link to={`/proofs/${p.id}`} className="strong">
                  {p.title}
                </Link>
                <div className="muted small">{p.author?.displayName}</div>
              </td>
              <td data-label="Ran in">{envLabel[p.environment?.kind ?? 0]}</td>
              <td className="num" data-label="Evidence">{p.evidenceCount}</td>
              <td>
                <SensitivityBadge sensitivity={p.sensitivity} />
              </td>
              <td className="muted nowrap">{ago(date(p.updateTime))}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
