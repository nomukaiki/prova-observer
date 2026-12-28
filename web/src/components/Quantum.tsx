import type { ReactNode } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { date, proofs } from "../api";
import { ago } from "../format";
import { useAsync } from "../useAsync";
import { usePage } from "../analytics";
import { Link, Loading, ErrorBox } from "./ui";
import type { DeletedProof, Proof } from "../gen/prova/v1/proof_pb";

// Schrödinger's proof (ADR 0028): pages for proofs that are gone and for pages that never
// were, with Prova's cat. A proof in the trash is in superposition (restore it and it
// lives); one deleted for good did not survive observation; a page nobody has observed is a
// closed box with the cat asleep on it.

export type BoxState = "superposition" | "collapsed" | "unobserved";

/** The cat and the box, line drawn in the text colour, with the tick in iris. */
export function QuantumCat({ state, className }: { state: BoxState; className?: string }) {
  return (
    <svg className={`qcat ${className ?? ""}`} viewBox="0 0 240 190" aria-hidden="true" focusable="false">
      {state === "superposition" && <Superposition />}
      {state === "collapsed" && <Collapsed />}
      {state === "unobserved" && <Unobserved />}
    </svg>
  );
}

const OpenBoxBack = () => (
  <>
    <path className="q-fill" d="M86 92 L190 92 L168 106 L64 106 Z" />
    <path className="q-fill" d="M64 106 L86 92 L72 72 L48 86 Z" />
    <path className="q-fill" d="M190 92 L168 106 L186 120 L208 106 Z" />
  </>
);

const BoxFront = () => (
  <>
    <path className="q-fill" d="M168 106 L190 92 L190 152 L168 168 Z" />
    <rect className="q-fill" x="64" y="106" width="104" height="62" />
  </>
);

/** The cat's head; eyes look ahead, or right with lookRight. */
const Head = ({ lookRight }: { lookRight?: boolean }) => {
  const dx = lookRight ? 6 : 0;
  return (
    <>
      <path className="q-fill" d="M102 112 C100 98 101 86 106 78 L104 58 L119 70 C123 69 129 69 133 70 L148 58 L146 78 C151 86 152 98 150 112 C140 118 112 118 102 112 Z" />
      <path className="q-line" d="M108 66 L110 74 M144 66 L142 74" />
      <circle cx={117 + dx} cy="88" r="2.8" fill="currentColor" />
      <circle cx={135 + dx} cy="88" r="2.8" fill="currentColor" />
      <path className="q-line" d={`M${123 + dx} 96 L${126 + dx} 99 L${129 + dx} 96`} />
      {lookRight ? (
        <path className="q-line" d="M112 97 L96 94 M112 101 L97 104" />
      ) : (
        <path className="q-line" d="M126 99 V102 M126 102 Q122 105 119 103 M126 102 Q130 105 133 103 M112 97 L96 94 M112 101 L97 103 M140 97 L156 94 M140 101 L155 103" />
      )}
    </>
  );
};

/** In the trash: the cat peeks out of the open box and the tick is half there. */
const Superposition = () => (
  <>
    <OpenBoxBack />
    <Head />
    <BoxFront />
    <path className="q-fill" d="M104 108 C104 101 115 101 115 108" />
    <path className="q-fill" d="M137 108 C137 101 148 101 148 108" />
    <path className="q-tick" d="M94 138 L107 151" />
    <path className="q-tick q-dots q-flicker" d="M107 151 L136 122" />
  </>
);

/** Deleted for good: the box is open and empty, the tick a dotted ghost, the cat looks in. */
const Collapsed = () => (
  <>
    <g transform="translate(22 0)">
      <OpenBoxBack />
      <BoxFront />
      <path className="q-ghost q-dots" d="M94 138 L107 151 L136 122" />
    </g>
    <path className="q-fill" d="M60 166 C74 168 82 160 78 150" />
    <path className="q-fill" d="M30 126 C18 140 16 160 22 168 L62 168 C68 158 66 138 54 124 Z" />
    <path className="q-line" d="M36 150 V167 M48 150 V167" />
    <g transform="translate(-58 48) scale(.78)">
      <Head lookRight />
    </g>
  </>
);

/** Never observed: a closed box with a question mark, the cat asleep on top. */
const Unobserved = () => (
  <>
    <BoxFront />
    <path className="q-fill" d="M86 92 L190 92 L168 106 L64 106 Z" />
    <path className="q-fill" d="M92 100 C88 80 110 70 132 72 C156 74 170 84 168 100 Z" />
    <path className="q-fill" d="M84 100 C78 92 80 80 88 76 L88 64 L97 72 C101 71 105 71 109 72 L117 64 L117 77 C123 82 123 94 118 100 Z" />
    <path className="q-line" d="M91 87 Q94 89 97 87 M106 87 Q109 89 112 87 M101 93 L102 94 L103 93" />
    <path className="q-line" d="M164 96 C172 100 172 112 164 116" />
    <text className="q-zz" x="128" y="58" fontSize="13">z</text>
    <text className="q-zz q-zz2" x="140" y="46" fontSize="17">z</text>
    <text className="q-mark" x="106" y="148" fontSize="28">?</text>
  </>
);

/** A full page in the theme: the drawing, a small code line, a headline, text and actions. */
export function QuantumPage({
  state,
  code,
  title,
  children,
  actions,
}: {
  state: BoxState;
  code: string;
  title: string;
  children?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <section className={`quantum ${state}`}>
      <QuantumCat state={state} />
      <div className="quantum-text">
        <p className="quantum-code">{code}</p>
        <h1>{title}</h1>
        {children}
        {actions && <div className="quantum-actions">{actions}</div>}
      </div>
    </section>
  );
}

/** 404: a page or proof nobody has observed. */
export function NotFound({ what = "page" }: { what?: "page" | "proof" | "application" }) {
  usePage("Not found");
  const path = window.location.pathname;
  return (
    <QuantumPage
      state="unobserved"
      code={`404 · ⟨${path.length > 40 ? path.slice(0, 39) + "…" : path}|ψ⟩ = 0`}
      title={what === "page" ? "Nobody has observed this page." : `No ${what} has been observed here.`}
      actions={
        <>
          <Link to="/" className="button primary">
            Applications
          </Link>
          <Link to="/proofs" className="button">
            All proofs
          </Link>
        </>
      }
    >
      <p className="lead">{what === "page" ? "Not even the cat. Until someone does, it doesn't exist." : "The box is closed and the cat is asleep on it."}</p>
      <p className="muted">
        {what === "page"
          ? "Check the address, or start from something that does."
          : `This team has no ${what} with this link. Check the link, or it may belong to another team.`}
      </p>
    </QuantumPage>
  );
}

const longDate = (d?: Date) => (d ? d.toLocaleDateString(undefined, { day: "numeric", month: "long", year: "numeric" }) : "");

/** A proof the team no longer has: what is left of it (410), or a 404 when nothing is. */
export function MissingProof({ id, error, retry }: { id: string; error: unknown; retry: () => void }) {
  const notFound = error instanceof ConnectError && error.code === Code.NotFound;
  const gone = useAsync(() => (notFound ? proofs.getDeletedProof({ id }) : Promise.resolve(undefined)), [id, notFound]);
  if (!notFound) return <ErrorBox error={error} retry={retry} />;
  if (gone.error) return <NotFound what="proof" />;
  if (!gone.data) return <Loading />;
  return gone.data.deletedProof ? <ProofGone d={gone.data.deletedProof} /> : <NotFound what="proof" />;
}

/** 410: the proof was deleted for good. Someone opened the box. */
export function ProofGone({ d }: { d: DeletedProof }) {
  usePage("Deleted proof");
  const deleted = date(d.deleteTime);
  const purged = date(d.purgeTime);
  const deleter = d.deletedBy?.displayName || "Someone";
  const atOnce = d.purgedBy && deleted && purged && Math.abs(purged.getTime() - deleted.getTime()) < 60_000;
  let story: ReactNode;
  if (atOnce) story = <>{d.purgedBy!.displayName || "Someone"} deleted it for good on {longDate(purged)}.</>;
  else if (d.purgedBy)
    story = (
      <>
        {deleter} moved it to Deleted on {longDate(deleted)}, and {d.purgedBy.displayName || "someone"} deleted it for good on {longDate(purged)}.
      </>
    );
  else
    story = (
      <>
        {deleter} moved it to Deleted on {longDate(deleted)}. Nobody restored it within 30 days, so on {longDate(purged)} it was deleted for good.
      </>
    );
  const prs = d.links.filter((l) => l.pullRequestNumber > 0);
  return (
    <QuantumPage
      state="collapsed"
      code="410 Gone · |ψ⟩ = |deleted⟩, p = 1.00"
      title="Someone opened the box."
      actions={
        <>
          {d.app ? (
            <Link to={`/apps/${encodeURIComponent(d.app)}`} className="button primary">
              Open {d.app}
            </Link>
          ) : (
            <Link to="/proofs" className="button primary">
              All proofs
            </Link>
          )}
          {prs.slice(0, 2).map((l) => (
            <a key={`${l.repository}#${l.pullRequestNumber}`} className="button" href={l.pullRequestUrl || `https://github.com/${l.repository}/pull/${l.pullRequestNumber}`} target="_blank" rel="noreferrer">
              {l.repository.split("/")[1]}#{l.pullRequestNumber} ↗
            </a>
          ))}
        </>
      }
    >
      <p className="lead">The proof did not survive observation.</p>
      <dl className="quantum-facts">
        <dt>Proof</dt>
        <dd>{d.title}</dd>
        <dt>Deleted</dt>
        <dd>{story}</dd>
        {prs.length > 0 && (
          <>
            <dt>{prs.length === 1 ? "Pull request" : "Pull requests"}</dt>
            <dd>{prs.map((l) => `${l.repository}#${l.pullRequestNumber}${l.pullRequestTitle ? ` ${l.pullRequestTitle}` : ""}`).join(", ")}</dd>
          </>
        )}
      </dl>
      <p className="muted">Its steps and evidence went with it, so there is nothing to restore. If the pull request still needs a proof, ask the agent for a new one.</p>
    </QuantumPage>
  );
}

/** A proof in the trash opened from a link: both here and gone until someone decides. */
export function ProofInBox({ p, until, onOpen, onRestore }: { p: Proof; until: string; onOpen: () => void; onRestore: () => void }) {
  usePage("Proof in trash");
  const who = p.deletedBy?.displayName || "Someone";
  const when = date(p.deleteTime);
  return (
    <QuantumPage
      state="superposition"
      code="|ψ⟩ = (|here⟩ + |gone⟩) / √2"
      title="This proof is both here and gone."
      actions={
        <>
          {p.canDelete && (
            <button className="button primary" onClick={onRestore}>
              Restore
            </button>
          )}
          <button className={`button ${p.canDelete ? "" : "primary"}`} onClick={onOpen}>
            Open the box
          </button>
          {p.app && (
            <Link to={`/apps/${encodeURIComponent(p.app)}`} className="button">
              Open {p.app}
            </Link>
          )}
        </>
      }
    >
      <p className="lead">
        {who} moved “{p.title}” to Deleted {when ? ago(when) : ""}.
      </p>
      <p className="muted">
        Until {until} it is in the box: restore it and it lives, leave it and it is deleted for good with its evidence.
        {!p.canDelete && " Its author or a team admin can restore it."}
      </p>
    </QuantumPage>
  );
}
