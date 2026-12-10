import { useEffect, useRef, useState, type CSSProperties } from "react";
import { EvidenceKind, EvidenceState, DataSource, type Evidence, type HttpExchange } from "../gen/prova/v1/evidence_pb";
import { bytes, kindLabel, sourceLabel } from "../format";

function prettyBody(body: string): string {
  try {
    return JSON.stringify(JSON.parse(body), null, 2);
  } catch {
    return body;
  }
}

function Headers({ headers }: { headers: { name: string; value: string }[] }) {
  if (headers.length === 0) return null;
  return (
    <pre className="headers">
      {headers.map((h) => `${h.name}: ${h.value}`).join("\n")}
    </pre>
  );
}

function HttpView({ x }: { x: HttpExchange }) {
  const ok = x.status >= 200 && x.status < 400;
  return (
    <div className="http">
      <div className="http-line">
        <span className="method">{x.method}</span> <code className="url">{x.url}</code>
      </div>
      <Headers headers={x.requestHeaders} />
      {x.requestBody && <pre>{prettyBody(x.requestBody)}</pre>}
      <div className="http-line">
        <span className={`http-status ${ok ? "ok" : "bad"}`}>{x.status}</span>
        {x.durationMs > 0n && <span className="muted small"> {x.durationMs.toString()} ms</span>}
      </div>
      <Headers headers={x.responseHeaders} />
      {x.responseBody && <pre>{prettyBody(x.responseBody)}</pre>}
    </div>
  );
}

function Body({ e }: { e: Evidence }) {
  if (e.state === EvidenceState.UPLOADING) return <p className="muted">Upload in progress…</p>;
  switch (e.kind) {
    case EvidenceKind.SCREENSHOT:
      return e.url ? (
        <a className="shot" href={e.url} target="_blank" rel="noreferrer">
          <img src={e.url} alt={e.title || "Screenshot"} loading="lazy" />
        </a>
      ) : null;
    case EvidenceKind.VIDEO:
      return e.url ? <video src={e.url} controls preload="metadata" className="video" /> : null;
    case EvidenceKind.HTTP_EXCHANGE:
      return e.httpExchange ? <HttpView x={e.httpExchange} /> : null;
    case EvidenceKind.NOTE:
      return <div className="note">{e.text}</div>;
    case EvidenceKind.LOG:
      return e.text ? <pre className="log">{e.text}</pre> : <FileLink e={e} />;
    default:
      return <FileLink e={e} />;
  }
}

function FileLink({ e }: { e: Evidence }) {
  if (!e.url) return null;
  return (
    <a className="button small" href={e.url} download>
      Download {e.contentType || "file"} ({bytes(e.sizeBytes)})
    </a>
  );
}

export function EvidenceCard({ e }: { e: Evidence }) {
  return (
    <figure className="evidence card">
      <figcaption>
        <span className="kind">{kindLabel[e.kind]}</span>
        <span className="strong">{e.title}</span>
        <span className={`badge ${e.dataSource === DataSource.SYNTHETIC ? "synthetic" : "sensitive"}`}>{sourceLabel[e.dataSource]}</span>
      </figcaption>
      {e.description && <p className="muted">{e.description}</p>}
      <Body e={e} />
    </figure>
  );
}

/** Screenshots and videos that can be shown large: ready, with a URL. */
export function isMedia(e: Evidence): boolean {
  return (e.kind === EvidenceKind.SCREENSHOT || e.kind === EvidenceKind.VIDEO) && e.state !== EvidenceState.UPLOADING && !!e.url;
}

function SourceBadge({ e }: { e: Evidence }) {
  const synthetic = e.dataSource === DataSource.SYNTHETIC;
  return <span className={`badge ${synthetic ? "synthetic" : "sensitive"}`}>{sourceLabel[e.dataSource]}</span>;
}

/** One screenshot or video in a gallery row. Its flex size follows the media's aspect ratio,
 *  so a row's items share one height and fill the width (a justified layout): wide desktop
 *  shots get the whole row, tall phone shots sit side by side, and none is taller than the
 *  screen. */
function Media({ e, onOpen }: { e: Evidence; onOpen?: (e: Evidence) => void }) {
  const [ratio, setRatio] = useState(16 / 10);
  const fit = (w: number, h: number) => w > 0 && h > 0 && setRatio(w / h);
  const style = { "--ar": ratio.toFixed(4) } as CSSProperties;
  const video = e.kind === EvidenceKind.VIDEO;
  return (
    <figure className={`media ${video ? "is-video" : ""}`} style={style}>
      {video ? (
        <video src={e.url} controls preload="metadata" onLoadedMetadata={(v) => fit(v.currentTarget.videoWidth, v.currentTarget.videoHeight)} />
      ) : (
        <button type="button" className="media-open" onClick={() => onOpen?.(e)} aria-label={`Enlarge: ${e.title || "screenshot"}`}>
          <img src={e.url} alt={e.title || "Screenshot"} loading="lazy" onLoad={(i) => fit(i.currentTarget.naturalWidth, i.currentTarget.naturalHeight)} />
        </button>
      )}
      <figcaption>
        <span className="media-title">{e.title || (video ? "Video" : "Screenshot")}</span>
        <SourceBadge e={e} />
        {e.description && <span className="media-desc">{e.description}</span>}
      </figcaption>
    </figure>
  );
}

/** A step's evidence: screenshots and videos large in a justified gallery, then the rest
 *  (requests, logs, notes, files) as cards. */
export function EvidenceGroup({ items, onOpen }: { items: Evidence[]; onOpen?: (e: Evidence) => void }) {
  const media = items.filter(isMedia);
  const rest = items.filter((e) => !isMedia(e));
  if (items.length === 0) return null;
  return (
    <>
      {media.length > 0 && (
        <div className="gallery">
          {media.map((e) => (
            <Media key={e.id} e={e} onOpen={onOpen} />
          ))}
        </div>
      )}
      {rest.length > 0 && (
        <div className="evidence-list">
          {rest.map((e) => (
            <EvidenceCard key={e.id} e={e} />
          ))}
        </div>
      )}
    </>
  );
}

/** Full-screen view of one screenshot, with the proof's other screenshots a key press away. */
export function Lightbox({ shots, index, label, onIndex, onClose }: {
  shots: Evidence[];
  index: number;
  label: (e: Evidence) => string;
  onIndex: (i: number) => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const [full, setFull] = useState(false);
  const e = shots[index];
  useEffect(() => setFull(false), [index]);
  const go = (d: number) => onIndex((index + d + shots.length) % shots.length);
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
  }, []);
  useEffect(() => {
    const key = (k: KeyboardEvent) => {
      if (shots.length < 2) return;
      if (k.key === "ArrowRight") go(1);
      if (k.key === "ArrowLeft") go(-1);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });
  if (!e) return null;
  return (
    <dialog ref={ref} className="lightbox" onClose={onClose} onClick={(c) => c.target === c.currentTarget && ref.current?.close()}>
      <div className="lightbox-bar">
        <span className="lightbox-label">{label(e)}</span>
        <span className="strong">{e.title}</span>
        <SourceBadge e={e} />
        <span className="spacer" />
        {shots.length > 1 && (
          <span className="muted small nowrap">
            {index + 1} / {shots.length}
          </span>
        )}
        <a className="button small" href={e.url} target="_blank" rel="noreferrer">
          Original ↗
        </a>
        <button className="button small" onClick={() => ref.current?.close()} autoFocus>
          Close
        </button>
      </div>
      <div className={`lightbox-stage ${full ? "full" : ""}`} onClick={(c) => c.target === c.currentTarget && ref.current?.close()}>
        {shots.length > 1 && (
          <button className="lightbox-nav prev" onClick={() => go(-1)} aria-label="Previous screenshot">
            ‹
          </button>
        )}
        <img src={e.url} alt={e.title || "Screenshot"} onClick={() => setFull(!full)} title={full ? "Fit to screen" : "Actual size"} />
        {shots.length > 1 && (
          <button className="lightbox-nav next" onClick={() => go(1)} aria-label="Next screenshot">
            ›
          </button>
        )}
      </div>
    </dialog>
  );
}
