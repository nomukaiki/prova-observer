import { useState, type CSSProperties } from "react";
import type { Comment } from "../gen/prova/v1/comment_pb";
import { PinMarkers } from "./Comments";
import { EvidenceKind, EvidenceState, DataSource, type Evidence, type HttpExchange } from "../gen/prova/v1/evidence_pb";
import { bytes, clock, kindLabel, sourceLabel } from "../format";
import { Markdown } from "./Markdown";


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
  if (e.state === EvidenceState.NOT_STORED)
    return <p className="muted not-stored">Not stored: the team's storage was full when this was added.</p>;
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
      return <Markdown className="note" text={e.text} />;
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
function Media({ e, onOpen, threads, onOpenPin }: { e: Evidence; onOpen?: (e: Evidence, at?: number) => void; threads?: Comment[]; onOpenPin?: (t: Comment) => void }) {
  const [ratio, setRatio] = useState(16 / 10);
  const fit = (w: number, h: number) => w > 0 && h > 0 && setRatio(w / h);
  const style = { "--ar": ratio.toFixed(4) } as CSSProperties;
  const video = e.kind === EvidenceKind.VIDEO;
  const open = threads?.filter((t) => t.evidenceId === e.id && !t.resolved).length ?? 0;
  return (
    <figure className={`media ${video ? "is-video" : ""}`} style={style}>
      {video ? (
        <div className="media-frame media-video">
          <button type="button" className="media-open" onClick={() => onOpen?.(e)} aria-label={`Open in the video viewer: ${e.title || "video"}`}>
            {/* The first frame as a poster; the viewer plays it with its steps and comments. */}
            <video src={`${e.url}#t=0.1`} preload="metadata" muted playsInline onLoadedMetadata={(v) => fit(v.currentTarget.videoWidth, v.currentTarget.videoHeight)} />
            <span className="media-play" aria-hidden>
              ▶
            </span>
          </button>
        </div>
      ) : (
        <div className="media-frame">
          <button type="button" className="media-open" onClick={() => onOpen?.(e)} aria-label={`Open in the viewer: ${e.title || "screenshot"}`}>
            <img src={e.url} alt={e.title || "Screenshot"} loading="lazy" onLoad={(i) => fit(i.currentTarget.naturalWidth, i.currentTarget.naturalHeight)} />
          </button>
          {threads && onOpenPin && <PinMarkers threads={threads.filter((t) => t.evidenceId === e.id)} onOpen={onOpenPin} />}
        </div>
      )}
      <figcaption>
        <span className="media-title">{e.title || (video ? "Video" : "Screenshot")}</span>
        <SourceBadge e={e} />
        {video && open > 0 && (
          <span className="pill tiny comments-pill">
            {open} open comment{open === 1 ? "" : "s"}
          </span>
        )}
        {e.description && <span className="media-desc">{e.description}</span>}
        {video && e.markers.length > 0 && (
          <span className="media-chips" aria-label="Steps in this video">
            {e.markers.map((m, i) => (
              <button key={i} type="button" onClick={() => onOpen?.(e, Number(m.startMs) / 1000)} title="Open the video at this step">
                <span className="marker-time">{clock(Number(m.startMs) / 1000)}</span>
                {m.title}
              </button>
            ))}
          </span>
        )}
      </figcaption>
    </figure>
  );
}

/** A step's evidence: screenshots and videos large in a justified gallery, then the rest
 *  (requests, logs, notes, files) as cards. */
export function EvidenceGroup({ items, onOpen, threads, onOpenPin }: {
  items: Evidence[];
  /** Opens a screenshot or video in its viewer; at is where a video starts, in seconds. */
  onOpen?: (e: Evidence, at?: number) => void;
  /** The proof's comment threads; open pins show on their screenshots. */
  threads?: Comment[];
  onOpenPin?: (t: Comment) => void;
}) {
  const media = items.filter(isMedia);
  const rest = items.filter((e) => !isMedia(e));
  if (items.length === 0) return null;
  return (
    <>
      {media.length > 0 && (
        <div className="gallery">
          {media.map((e) => (
            <Media key={e.id} e={e} onOpen={onOpen} threads={threads} onOpenPin={onOpenPin} />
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
