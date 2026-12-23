import { Fragment, useState } from "react";
import type { Proof } from "../gen/prova/v1/proof_pb";
import { date } from "../api";
import { ago, envLabel } from "../format";
import { AppLabel, Link, RepoLinks, SensitivityBadge, StatusBadge } from "./ui";
import { replacement, ReplacedIcon, ReviewBadge } from "./ProofReview";
import { WaitingPill } from "./People";
import { markdownToText } from "./Markdown";

/** Selection of proofs in a list, for moving or deleting several at once. */
export interface Selection {
  ids: Set<string>;
  set: (ids: string[], on: boolean) => void;
}

const collapsedKey = "prova.collapsed-versions";

/** The proofs whose replaced versions the person collapsed, kept for this tab. */
function loadCollapsed(): Set<string> {
  try {
    return new Set(JSON.parse(sessionStorage.getItem(collapsedKey) ?? "[]"));
  } catch {
    return new Set();
  }
}

/** Puts each replaced proof under the newest proof in the list that replaces it, directly or
 * through versions in between. One whose replacement is not in the list stays on its own. */
function tree(proofs: Proof[]): { p: Proof; replaced: Proof[] }[] {
  const listed = new Map(proofs.map((p) => [p.id, p]));
  const replaced = new Map<string, Proof[]>();
  const roots: Proof[] = [];
  for (const p of proofs) {
    let top = p;
    const seen = new Set([p.id]);
    for (let next = listed.get(replacement(top)?.id ?? ""); next && !seen.has(next.id); next = listed.get(replacement(top)?.id ?? "")) {
      seen.add(next.id);
      top = next;
    }
    if (top === p) roots.push(p);
    else replaced.set(top.id, [...(replaced.get(top.id) ?? []), p]);
  }
  return roots.map((p) => ({ p, replaced: replaced.get(p.id) ?? [] }));
}

/** Proofs as rows, in the order given, that show what each is about: status, where it
 * belongs, the scenario summary and up to three screenshots. Replaced proofs are a tree under
 * the one that replaced them, which can be collapsed. */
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
  const [collapsed, setCollapsed] = useState(loadCollapsed);
  const toggle = (id: string) => {
    const next = new Set(collapsed);
    if (!next.delete(id)) next.add(id);
    setCollapsed(next);
    try {
      sessionStorage.setItem(collapsedKey, JSON.stringify([...next]));
    } catch {
      // Without storage the choice lasts until the page is left.
    }
  };
  const row = (p: Proof) => ({ p, showLinks, selection, showApp, fresh: showViewed && !p.viewed });
  return (
    <ul className="card flush proof-rows">
      {tree(proofs).map(({ p, replaced }) => {
        if (replaced.length === 0) return <ProofRow key={p.id} {...row(p)} />;
        const open = !collapsed.has(p.id);
        const hidden = open ? 0 : replaced.filter((r) => selection?.ids.has(r.id)).length;
        return (
          <Fragment key={p.id}>
            <ProofRow {...row(p)} hasTree />
            <li className={`proof-tree ${selection ? "selectable" : ""}`}>
              <button type="button" className="tree-toggle" aria-expanded={open} onClick={() => toggle(p.id)}>
                <span className="tree-caret" aria-hidden>
                  ▸
                </span>
                {replaced.length} replaced {replaced.length === 1 ? "proof" : "proofs"}
                {hidden > 0 && ` (${hidden} selected)`}
              </button>
              {open && (
                <ul className="tree-rows">
                  {replaced.map((r) => (
                    <li key={r.id}>
                      <ProofRow {...row(r)} nested />
                    </li>
                  ))}
                </ul>
              )}
            </li>
          </Fragment>
        );
      })}
    </ul>
  );
}

function ProofRow({
  p,
  showLinks,
  selection,
  showApp,
  fresh,
  hasTree = false,
  nested = false,
}: {
  p: Proof;
  showLinks: boolean;
  selection?: Selection;
  showApp: boolean;
  fresh: boolean;
  /** Its replaced proofs follow it. */
  hasTree?: boolean;
  /** It sits under the proof that replaced it. */
  nested?: boolean;
}) {
  const Row = nested ? "div" : "li";
  const on = !!selection?.ids.has(p.id);
  const env = envLabel[p.environment?.kind ?? 0];
  const more = p.evidenceCount - p.previews.length;
  const newer = replacement(p);
  return (
    <Row className={`proof-row ${hasTree ? "has-tree" : ""} ${on ? "selected" : ""} ${selection ? "selectable" : ""} ${fresh ? "unviewed" : ""} ${newer ? "replaced" : ""}`}>
      {selection && <input type="checkbox" className="row-check" checked={on} onChange={() => selection.set([p.id], !on)} aria-label={`Select ${p.title}`} />}
      <div className="row-main">
        <div className="row-top">
          {showApp && <AppLabel app={p.app} />}
          <StatusBadge status={p.status} />
          <ReviewBadge verdict={p.review?.verdict} by={p.review?.reviewer?.displayName} />
          <WaitingPill p={p} />
          {p.closeTime && (
            <span className="badge closed-badge" title={`Closed by ${p.closedBy?.displayName ?? "someone"}`}>
              closed
            </span>
          )}
          {newer && nested && (
            <span className="badge superseded">
              <ReplacedIcon /> replaced
            </span>
          )}
          {newer && !nested && (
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
    </Row>
  );
}
