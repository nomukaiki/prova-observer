import type { Proof } from "../gen/prova/v1/proof_pb";
import { date } from "../api";
import { ago, envLabel } from "../format";
import { Link, SensitivityBadge, StatusBadge } from "./ui";

export function ProofTable({ proofs, showLinks = true }: { proofs: Proof[]; showLinks?: boolean }) {
  return (
    <div className="card flush">
      <table className="table stack">
        <thead>
          <tr>
            <th>Status</th>
            <th>Proof</th>
            {showLinks && <th>Pull request</th>}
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
                <Link to={`/proofs/${p.id}`} className="strong">
                  {p.title}
                </Link>
                <div className="muted small">{p.author?.displayName}</div>
              </td>
              {showLinks && (
                <td>
                  {p.links.map((l) => (
                    <div key={`${l.repository}#${l.pullRequestNumber}`}>
                      <Link to={`/pulls/${l.repository}/${l.pullRequestNumber}`}>
                        {l.repository}#{l.pullRequestNumber}
                      </Link>
                    </div>
                  ))}
                </td>
              )}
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
