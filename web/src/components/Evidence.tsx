import { useState } from "react";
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
  const [zoom, setZoom] = useState(false);
  if (e.state === EvidenceState.UPLOADING) return <p className="muted">Upload in progress…</p>;
  switch (e.kind) {
    case EvidenceKind.SCREENSHOT:
      return e.url ? (
        <button className={`shot ${zoom ? "zoom" : ""}`} onClick={() => setZoom(!zoom)} aria-label={zoom ? "Shrink screenshot" : "Enlarge screenshot"}>
          <img src={e.url} alt={e.title || "Screenshot"} loading="lazy" />
        </button>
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
