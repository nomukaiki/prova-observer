import type { Proof } from "../gen/prova/v1/proof_pb";
import { date } from "../api";
import { ago, envLabel } from "../format";
import { AppLabel, Link, RepoLinks, SensitivityBadge, StatusBadge } from "./ui";
import { replacement, ReplacedIcon, ReviewBadge } from "./ProofReview";
import { markdownToText } from "./Markdown";

/** Selection of proofs in a list, for moving or deleting several at once. */
export interface Selection {
  ids: Set<string>;
  set: (ids: string[], on: boolean) => void;
}

/** Proofs as rows, in the order given, that show what each is about: status, where it
 * belongs, the scenario summary and up to three screenshots. */
export function ProofList({
  proofs,
  showLinks = true,
  selection,
  showViewed = false,
  showApp = true,
}: {
  proofs: Proof[];
  showLinks?: boolean;
  selection?: Selection;
  /** Mark proofs the person has not opened yet (inbox). */
  showViewed?: boolean;
  /** Show each proof's app (off on an app's own page). */
  showApp?: boolean;
}) {
  return (
    <ul className="card flush proof-rows">
      {proofs.map((p) => (
        <ProofRow key={p.id} p={p} showLinks={showLinks} selection={selection} showApp={showApp} fresh={showViewed && !p.viewed} />
      ))}
    </ul>
  );
}

function ProofRow({ p, showLinks, selection, showApp, fresh }: { p: Proof; showLinks: boolean; selection?: Selection; showApp: boolean; fresh: boolean }) {
  const on = !!selection?.ids.has(p.id);
  const env = envLabel[p.environment?.kind ?? 0];
  const more = p.evidenceCount - p.previews.length;
  const newer = replacement(p);
  return (
    <li className={`proof-row ${on ? "selected" : ""} ${selection ? "selectable" : ""} ${fresh ? "unviewed" : ""} ${newer ? "replaced" : ""}`}>
      {selection && <input type="checkbox" className="row-check" checked={on} onChange={() => selection.set([p.id], !on)} aria-label={`Select ${p.title}`} />}
      <div className="row-main">
        <div className="row-top">
          {showApp && <AppLabel app={p.app} />}
          <StatusBadge status={p.status} />
          <ReviewBadge verdict={p.review?.verdict} by={p.review?.reviewer?.displayName} />
          {p.closeTime && (
            <span className="badge closed-badge" title={`Closed by ${p.closedBy?.displayName ?? "someone"}`}>
              closed
            </span>
          )}
          {newer && (
            <Link to={`/proofs/${newer.id}`} className="badge superseded" title={`Replaced by “${newer.title}”: open the newer proof`}>
              <ReplacedIcon /> replaced by newer proof <span aria-hidden>→</span>
            </Link>
          )}
          {p.supersedes && (
            <span className="badge replaces" title={`Replaces “${p.supersedes.title}”`}>
              new version
            </span>
          )}
          {p.version && <span className="pill version-pill">{p.version}</span>}
          {showLinks && (showApp || !p.withoutRepository) && <RepoLinks links={p.links} />}
        </div>
        <Link to={`/proofs/${p.id}`} className="row-title">
          {fresh && <span className="new-dot" title="New: you have not opened this proof yet" aria-label="New, " />}
          {p.title}
        </Link>
        {p.summary && <p className="row-summary">{markdownToText(p.summary)}</p>}
        <div className="row-meta">
          {p.author?.displayName && <span>{p.author.displayName}</span>}
          {env && <span>ran in {env}</span>}
          <span>
            {p.evidenceCount} evidence {p.evidenceCount === 1 ? "item" : "items"}
          </span>
          {p.evidenceCount > 0 && <SensitivityBadge sensitivity={p.sensitivity} />}
          {p.deleteTime ? <span className="nowrap">deleted {ago(date(p.deleteTime))}</span> : <span className="nowrap">{ago(date(p.createTime))}</span>}
        </div>
      </div>
      {p.previews.length > 0 && (
        <Link to={`/proofs/${p.id}`} className="row-shots">
          {p.previews.map((e) => (
            <img key={e.id} src={e.url} alt={e.title || "Screenshot"} loading="lazy" />
          ))}
          {more > 0 && <span className="shots-more" title={`${more} more evidence ${more === 1 ? "item" : "items"}`}>+{more}</span>}
        </Link>
      )}
    </li>
  );
}
