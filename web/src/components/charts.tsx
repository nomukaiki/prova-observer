import { useEffect, useRef, useState, type ReactNode } from "react";

// Small SVG/HTML charts for the Usage page, drawn with the tokens in styles.css (--viz-*):
// thin marks, hairline grid, 4px rounded data ends, a hover layer on every plot and a
// table view under each one.

function useWidth<T extends HTMLElement>(): [React.RefObject<T | null>, number] {
  const ref = useRef<T>(null);
  const [w, setW] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setW(Math.floor(e.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, w];
}

/** Clean tick values from 0 to at least max. */
function ticks(max: number, count = 4): number[] {
  if (max <= 0) return [0, 1];
  const raw = max / count;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? raw;
  const out: number[] = [];
  for (let v = 0; v < max + step * 0.999; v += step) out.push(v);
  return out;
}

/** Byte ticks on 1024 steps so labels read 0 / 256 MB / 512 MB. */
function byteTicks(max: number): number[] {
  if (max <= 0) return [0, 1024];
  const unit = 1024 ** Math.max(0, Math.floor(Math.log(max) / Math.log(1024)));
  return ticks(max / unit).map((v) => v * unit);
}

export interface Point {
  label: string; // the x value as text (a date)
  value: number;
}

const pad = { top: 12, right: 12, bottom: 26, left: 64 };

/** One series over time: a 2px line over a 10% wash, crosshair and tooltip on hover. */
export function AreaChart({
  points,
  format,
  bytesScale,
  height = 220,
  emptyBefore,
  label,
}: {
  points: Point[];
  format: (v: number) => string;
  bytesScale?: boolean;
  height?: number;
  /** Points before this index have no recorded history; they are drawn muted. */
  emptyBefore?: number;
  label: string;
}) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const [hover, setHover] = useState<number | null>(null);
  const max = Math.max(0, ...points.map((p) => p.value));
  const ys = bytesScale ? byteTicks(max) : ticks(max);
  const top = ys[ys.length - 1] || 1;
  const w = Math.max(width, 200);
  const iw = w - pad.left - pad.right;
  const ih = height - pad.top - pad.bottom;
  const x = (i: number) => pad.left + (points.length <= 1 ? iw : (i / (points.length - 1)) * iw);
  const y = (v: number) => pad.top + ih - (v / top) * ih;
  const start = Math.min(Math.max(emptyBefore ?? 0, 0), Math.max(points.length - 1, 0));
  const shown = points.slice(start);
  const line = shown.map((p, i) => `${i ? "L" : "M"}${x(i + start).toFixed(1)},${y(p.value).toFixed(1)}`).join("");
  const area = shown.length ? `${line}L${x(points.length - 1).toFixed(1)},${y(0)}L${x(start).toFixed(1)},${y(0)}Z` : "";
  const xLabels = [0, Math.floor((points.length - 1) / 2), points.length - 1].filter((v, i, a) => a.indexOf(v) === i);

  const onMove = (e: React.PointerEvent<SVGRectElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    const i = Math.round(((e.clientX - r.left) / r.width) * (points.length - 1));
    setHover(Math.min(points.length - 1, Math.max(0, i)));
  };
  const h = hover !== null ? points[hover] : null;
  return (
    <div className="viz" ref={ref}>
      {width > 0 && (
        <svg width={w} height={height} role="img" aria-label={label}>
          {ys.map((t) => (
            <g key={t}>
              <line className="viz-grid" x1={pad.left} x2={w - pad.right} y1={y(t)} y2={y(t)} />
              <text className="viz-tick" x={pad.left - 8} y={y(t)} dy="0.32em" textAnchor="end">
                {format(t)}
              </text>
            </g>
          ))}
          <line className="viz-base" x1={pad.left} x2={w - pad.right} y1={y(0)} y2={y(0)} />
          {xLabels.map((i) => (
            <text key={i} className="viz-tick" x={x(i)} y={height - 6} textAnchor={i === 0 ? "start" : i === points.length - 1 ? "end" : "middle"}>
              {points[i]?.label}
            </text>
          ))}
          {start > 0 && (
            <text className="viz-tick" x={(x(0) + x(start)) / 2} y={pad.top + ih / 2} textAnchor="middle">
              {x(start) - x(0) > 120 ? "no history yet" : ""}
            </text>
          )}
          <path className="viz-area" d={area} />
          <path className="viz-line" d={line} />
          {h && hover !== null && hover >= start && (
            <>
              <line className="viz-cross" x1={x(hover)} x2={x(hover)} y1={pad.top} y2={y(0)} />
              <circle className="viz-dot" cx={x(hover)} cy={y(h.value)} r={4.5} />
            </>
          )}
          {shown.length > 0 && hover === null && <circle className="viz-dot" cx={x(points.length - 1)} cy={y(points[points.length - 1].value)} r={4.5} />}
          <rect
            x={pad.left}
            y={pad.top}
            width={iw}
            height={ih}
            fill="transparent"
            onPointerMove={onMove}
            onPointerLeave={() => setHover(null)}
          />
        </svg>
      )}
      {h && hover !== null && (
        <div className="viz-tip" style={{ left: Math.min(Math.max(x(hover), 70), w - 70), top: 0 }}>
          <div className="muted">{h.label}</div>
          <strong>{hover < start ? "no history" : format(h.value)}</strong>
        </div>
      )}
    </div>
  );
}

/** Columns from one baseline, one hue; hover shows the column's details. */
export function ColumnChart({
  columns,
  format,
  height = 180,
  label,
  detail,
}: {
  columns: Point[];
  format: (v: number) => string;
  height?: number;
  label: string;
  detail?: (i: number) => ReactNode;
}) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const [hover, setHover] = useState<number | null>(null);
  const max = Math.max(0, ...columns.map((c) => c.value));
  const ys = ticks(max).filter((t) => Number.isInteger(t));
  const top = ys[ys.length - 1] || 1;
  const left = 40;
  const w = Math.max(width, 200);
  const iw = w - left - pad.right;
  const ih = height - pad.top - pad.bottom;
  const band = iw / Math.max(columns.length, 1);
  const bw = Math.max(2, Math.min(24, band - 2));
  const y = (v: number) => pad.top + ih - (v / top) * ih;
  const every = Math.ceil(columns.length / Math.max(1, Math.floor(iw / 90)));
  return (
    <div className="viz" ref={ref}>
      {width > 0 && (
        <svg width={w} height={height} role="img" aria-label={label} onPointerLeave={() => setHover(null)}>
          {ys.map((t) => (
            <g key={t}>
              <line className="viz-grid" x1={left} x2={w - pad.right} y1={y(t)} y2={y(t)} />
              <text className="viz-tick" x={left - 8} y={y(t)} dy="0.32em" textAnchor="end">
                {format(t)}
              </text>
            </g>
          ))}
          {columns.map((c, i) => {
            const cx = left + band * i + band / 2;
            const hgt = y(0) - y(c.value);
            const r = Math.min(4, bw / 2, hgt);
            const x0 = cx - bw / 2;
            const d =
              hgt <= 0
                ? ""
                : `M${x0},${y(0)}V${y(c.value) + r}Q${x0},${y(c.value)} ${x0 + r},${y(c.value)}H${x0 + bw - r}Q${x0 + bw},${y(c.value)} ${x0 + bw},${y(c.value) + r}V${y(0)}Z`;
            return (
              <g key={i} onPointerEnter={() => setHover(i)}>
                <rect x={left + band * i} y={pad.top} width={band} height={ih} fill="transparent" />
                {d && <path className={`viz-col ${hover === i ? "on" : ""}`} d={d} />}
                {i % every === 0 && (
                  <text className="viz-tick" x={cx} y={height - 6} textAnchor="middle">
                    {c.label}
                  </text>
                )}
              </g>
            );
          })}
          <line className="viz-base" x1={left} x2={w - pad.right} y1={y(0)} y2={y(0)} />
        </svg>
      )}
      {hover !== null && columns[hover] && (
        <div className="viz-tip" style={{ left: Math.min(Math.max(left + band * hover + band / 2, 80), w - 80), top: 0 }}>
          <div className="muted">{columns[hover].label}</div>
          <strong>{format(columns[hover].value)}</strong>
          {detail?.(hover)}
        </div>
      )}
    </div>
  );
}

export interface BarRow {
  key: string;
  label: ReactNode;
  value: number;
  /** Shown after the label, muted. */
  note?: ReactNode;
  title?: string;
  onClick?: () => void;
}

/** Horizontal bars in one hue, label above each bar and one number at its end. */
export function BarList({ rows, format, empty }: { rows: BarRow[]; format: (v: number) => string; empty?: string }) {
  const max = Math.max(0, ...rows.map((r) => r.value));
  if (rows.length === 0) return <p className="muted small">{empty ?? "Nothing yet."}</p>;
  return (
    <ul className="barlist">
      {rows.map((r) => {
        const body = (
          <>
            <span className="barlist-label">
              <span className="barlist-name">{r.label}</span>
              {r.note && <span className="muted small"> {r.note}</span>}
            </span>
            <span className="barlist-track">
              <span className="barlist-bar" style={{ width: max > 0 ? `${Math.max((r.value / max) * 100, r.value > 0 ? 0.8 : 0)}%` : 0 }} />
              <span className="barlist-value">{format(r.value)}</span>
            </span>
          </>
        );
        return (
          <li key={r.key} title={r.title}>
            {r.onClick ? (
              <button type="button" className="barlist-row" onClick={r.onClick}>
                {body}
              </button>
            ) : (
              <div className="barlist-row">{body}</div>
            )}
          </li>
        );
      })}
    </ul>
  );
}

export interface Segment {
  key: string;
  label: string;
  value: number;
  /** 1..3: the categorical slot (fixed per category, never by rank). */
  slot: number;
}

/** One whole split into parts: a tall segmented bar with its legend. */
export function SegmentedBar({ segments, format, label }: { segments: Segment[]; format: (v: number) => string; label: string }) {
  const total = segments.reduce((s, x) => s + x.value, 0);
  const pct = (v: number) => (total > 0 ? (v / total) * 100 : 0);
  const desc = segments.map((s) => `${s.label} ${format(s.value)} (${Math.round(pct(s.value))}%)`).join(", ");
  return (
    <div>
      <div className="segbar" role="img" aria-label={`${label}: ${desc}`}>
        {segments
          .filter((s) => s.value > 0)
          .map((s) => (
            <span
              key={s.key}
              className={`segbar-part slot-${s.slot}`}
              style={{ flexGrow: s.value }}
              title={`${s.label}: ${format(s.value)} (${Math.round(pct(s.value))}%)`}
            >
              {pct(s.value) >= 12 && <span className={`segbar-label slot-${s.slot}`}>{Math.round(pct(s.value))}%</span>}
            </span>
          ))}
      </div>
      <ul className="legend">
        {segments.map((s) => (
          <li key={s.key}>
            <span className={`swatch slot-${s.slot}`} aria-hidden />
            {s.label} <span className="muted">{format(s.value)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** A meter for a limit: fill on a lighter track of the same hue, warning tone from 80%. */
export function Meter({ used, limit, label }: { used: number; limit: number; label: string }) {
  const p = limit > 0 ? Math.min(used / limit, 1) : 0;
  return (
    <div
      className={`meter ${p >= 0.8 ? "meter-warn" : ""}`}
      role="meter"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={limit}
      aria-valuenow={used}
    >
      <span style={{ width: `${Math.max(p * 100, used > 0 ? 1 : 0)}%` }} />
    </div>
  );
}

/** A collapsed table view of a chart's numbers. */
export function TableView({ head, rows }: { head: string[]; rows: ReactNode[][] }) {
  return (
    <details className="viz-table">
      <summary>Table</summary>
      <table className="table">
        <thead>
          <tr>
            {head.map((h, i) => (
              <th key={h} className={i ? "num" : ""}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              {r.map((c, j) => (
                <td key={j} className={j ? "num" : ""}>
                  {c}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </details>
  );
}
