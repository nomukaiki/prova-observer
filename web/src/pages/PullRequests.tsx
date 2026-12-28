import { proofs, repos } from "../api";
import { useAsync } from "../useAsync";
import { usePage } from "../analytics";
import { date } from "../api";
import { ago, shortSha } from "../format";
import { Empty, ErrorBox, Link, Loading, PRState } from "../components/ui";
import { ProofList } from "../components/ProofList";

export function PullRequests() {
  usePage("Pull requests");
  const list = useAsync(() => repos.listPullRequests({ pageSize: 100 }), [], ["pulls", "proofs"]);
  if (list.error) return <ErrorBox error={list.error} retry={list.reload} />;
  if (!list.data) return <Loading />;
  return (
    <>
      <div className="page-head">
        <h1>Pull requests</h1>
      </div>
      {list.data.pullRequests.length === 0 ? (
        <Empty title="No pull requests with proofs yet" />
      ) : (
        <div className="card flush">
          <table className="table stack">
            <thead>
              <tr>
                <th>Pull request</th>
                <th>State</th>
                <th className="num">Proofs</th>
                <th className="num">Passed</th>
                <th className="num">Failed</th>
                <th>Updated</th>
              </tr>
            </thead>
            <tbody>
              {list.data.pullRequests.map((pr) => (
                <tr key={`${pr.repository}#${pr.number}`}>
                  <td className="primary">
                    <Link to={`/pulls/${pr.repository}/${pr.number}`} className="strong">
                      {pr.title || `${pr.repository}#${pr.number}`}
                    </Link>
                    <div className="muted small">
                      {pr.repository}#{pr.number}
                      {pr.authorLogin && ` · ${pr.authorLogin}`}
                    </div>
                  </td>
                  <td data-label="State">{pr.state ? <PRState state={pr.state} /> : <span className="muted">unknown</span>}</td>
                  <td className="num" data-label="Proofs">{pr.proofCount}</td>
                  <td className="num" data-label="Passed">{pr.passedCount}</td>
                  <td className="num" data-label="Failed">{pr.failedCount}</td>
                  <td className="muted nowrap">{ago(date(pr.updateTime))}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

export function PullRequestDetail({ owner, name, number }: { owner: string; name: string; number: number }) {
  usePage("Pull request");
  const repository = `${owner}/${name}`;
  const pr = useAsync(() => repos.getPullRequest({ pullRequest: { repository, number } }), [repository, number], ["pulls"]);
  const list = useAsync(() => proofs.listProofs({ repository, pullRequestNumber: number, pageSize: 100 }), [repository, number], ["proofs", "pulls"]);
  const err = pr.error ?? list.error;
  if (err) return <ErrorBox error={err} />;
  if (!pr.data || !list.data) return <Loading />;
  const p = pr.data.pullRequest!;
  return (
    <>
      <div className="page-head">
        <div>
          <div className="crumbs">
            <Link to="/pulls">Pull requests</Link> / {repository}#{number}
          </div>
          <h1>{p.title || `${repository}#${number}`}</h1>
          <div className="muted">
            {p.state && <PRState state={p.state} />} {p.headRef && <code>{p.headRef}</code>} {p.headSha && <>at {shortSha(p.headSha)} </>}·{" "}
            <a href={p.url} target="_blank" rel="noreferrer">
              Open on GitHub ↗
            </a>
          </div>
        </div>
      </div>
      <ProofList proofs={list.data.proofs} showLinks={false} />
    </>
  );
}
