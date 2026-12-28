import { applications, usage } from "../api";
import { useAsync } from "../useAsync";
import { usePage } from "../analytics";
import { bytes } from "../format";
import { navigate, useLocation } from "../router";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import type { ActivityDay, AuthorActivity, GetUsageResponse, StorageQuota } from "../gen/prova/v1/usage_pb";
import { Empty, ErrorBox, Link, Loading } from "../components/ui";
import { AreaChart, BarList, ColumnChart, Meter, SegmentedBar, TableView, type Segment } from "../components/charts";

// The Usage page (ADR 0019): what the team stores, how it grows, and who publishes proofs.
// Every number covers the applications the viewer can see.

const ranges = [
  { days: 30, label: "30 days" },
  { days: 90, label: "90 days" },
  { days: 365, label: "12 months" },
];

const dayFmt = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", timeZone: "UTC" });
const fullFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" });
const parseDay = (d: string) => new Date(`${d}T00:00:00Z`);
const shortDay = (d: string) => dayFmt.format(parseDay(d));
const longDay = (d: string) => fullFmt.format(parseDay(d));
const n = (v: bigint | number) => Number(v);
const count = (v: number) => Math.round(v).toLocaleString();
const b = (v: number) => bytes(v);

const kindSlots: { key: string; label: string; slot: number; kinds: string[] }[] = [
  { key: "screenshot", label: "Screenshots", slot: 1, kinds: ["screenshot"] },
  { key: "video", label: "Videos", slot: 2, kinds: ["video"] },
  { key: "other", label: "Logs, files and notes", slot: 3, kinds: ["http_exchange", "log", "note", "file"] },
];

const kindNames: Record<string, string> = {
  screenshot: "Screenshots",
  video: "Videos",
  http_exchange: "HTTP exchanges",
  log: "Logs",
  note: "Notes",
  file: "Files",
};

function ageLabel(min: number, max: number): string {
  if (min === 0) return `Last ${max} days`;
  if (max === 0) return min >= 365 ? "Over a year" : `Over ${min} days`;
  return max === 365 ? `${min} days to a year` : `${min} to ${max} days`;
}

function authorLabel(a: AuthorActivity): { name: string; note: string } {
  switch (a.kind) {
    case "agent":
      return { name: a.name || "Agent", note: a.sponsorName ? `agent for ${a.sponsorName}` : "agent" };
    case "ci":
      return { name: a.name || "CI", note: "CI" };
    case "token":
      return { name: a.name || "API token", note: "API token" };
    default:
      return { name: a.name || "Someone", note: "person" };
  }
}

/** Sums days into weeks (ending on the last day) when the range is long. */
function weekly(days: ActivityDay[]): { label: string; days: ActivityDay[] }[] {
  const out: { label: string; days: ActivityDay[] }[] = [];
  for (let end = days.length; end > 0; end -= 7) {
    const chunk = days.slice(Math.max(0, end - 7), end);
    out.unshift({ label: shortDay(chunk[0].day), days: chunk });
  }
  return out;
}

export function Usage({ me }: { me: GetMeResponse }) {
  usePage("Usage");
  const { query } = useLocation();
  const app = query.get("app") ?? "";
  const days = ranges.some((r) => String(r.days) === query.get("days")) ? Number(query.get("days")) : 30;
  const apps = useAsync(() => applications.listApplications({}), []);
  const res = useAsync(() => usage.getUsage({ applicationId: app, days }), [app, days]);

  const go = (next: { app?: string; days?: number }) => {
    const q = new URLSearchParams();
    const a = next.app ?? app;
    const d = next.days ?? days;
    if (a) q.set("app", a);
    if (d !== 30) q.set("days", String(d));
    const s = q.toString();
    navigate(`/usage${s ? `?${s}` : ""}`);
  };

  const limited = !(me.kind === "operator" || me.role === "owner");
  return (
    <>
      <div className="page-head">
        <div>
          <h1>Usage</h1>
          <p className="muted small" style={{ margin: 0 }}>
            Evidence stored and proofs published{limited ? ", for the applications you can see" : ""}. Days are in UTC.
          </p>
        </div>
        <div className="filters">
          <select aria-label="Application" value={app} onChange={(e) => go({ app: e.target.value })}>
            <option value="">All applications</option>
            {apps.data?.applications.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
          <div className="segmented" role="group" aria-label="Period">
            {ranges.map((r) => (
              <button key={r.days} type="button" className={r.days === days ? "on" : ""} aria-pressed={r.days === days} onClick={() => go({ days: r.days })}>
                {r.label}
              </button>
            ))}
          </div>
        </div>
      </div>
      {res.error ? (
        <ErrorBox error={res.error} retry={res.reload} />
      ) : !res.data ? (
        <Loading />
      ) : (
        <UsageBody u={res.data} days={days} app={app} select={(id) => go({ app: id })} />
      )}
    </>
  );
}

// What counts against the limit: the distribution's figure when the limit is shared beyond
// this team, otherwise the whole team's storage.
function quotaUsed(q: StorageQuota): number {
  return n(q.usedBytes > 0n ? q.usedBytes : q.teamBytes);
}

function UsageBody({ u, days, app, select }: { u: GetUsageResponse; days: number; app: string; select: (id: string) => void }) {
  const total = n(u.storage?.bytes ?? 0n);
  const hist = u.history.map((d) => ({ label: shortDay(d.day), value: n(d.storage?.bytes ?? 0n), day: d.day }));
  const startIdx = Math.max(0, hist.findIndex((h) => h.day >= u.historyStart));
  const first = hist[startIdx]?.value ?? 0;
  const growth = total - first;
  const published = u.activity.reduce((s, d) => s + n(d.proofs), 0);
  const passed = u.activity.reduce((s, d) => s + n(d.passed), 0);
  const failed = u.activity.reduce((s, d) => s + n(d.failed), 0);
  const q = u.quota;

  if (n(u.proofs) === 0 && published === 0) {
    return (
      <Empty title="Nothing stored yet">
        <p className="muted">Storage and activity show here once agents publish proofs with evidence.</p>
      </Empty>
    );
  }

  const segments: Segment[] = kindSlots.map((k) => ({
    key: k.key,
    label: k.label,
    slot: k.slot,
    value: u.byKind.filter((x) => k.kinds.includes(x.kind)).reduce((s, x) => s + n(x.storage?.bytes ?? 0n), 0),
  }));
  const long = days > 90;
  const cols = long
    ? weekly(u.activity).map((w) => ({ label: w.label, value: w.days.reduce((s, d) => s + n(d.proofs), 0), days: w.days }))
    : u.activity.map((d) => ({ label: shortDay(d.day), value: n(d.proofs), days: [d] }));
  const sinceLabel = startIdx > 0 ? `since ${longDay(u.historyStart)}` : `in ${ranges.find((r) => r.days === days)?.label ?? `${days} days`}`;

  return (
    <>
      <div className="stats">
        <div className="card stat hero">
          <h3>Stored now</h3>
          <div className="stat-value">{b(total)}</div>
          <div className="muted small">
            {count(n(u.storage?.items ?? 0n))} evidence items in {count(n(u.proofs))} proofs
          </div>
        </div>
        <div className="card stat">
          <h3>Growth</h3>
          <div className="stat-value">
            {growth >= 0 ? "+" : "−"}
            {b(Math.abs(growth))}
          </div>
          <div className="muted small">{sinceLabel}</div>
        </div>
        <div className="card stat">
          <h3>Proofs published</h3>
          <div className="stat-value">{count(published)}</div>
          <div className="muted small">
            {count(passed)} passed · {count(failed)} failed
          </div>
        </div>
        {q && q.limitBytes > 0n ? (
          <div className="card stat">
            <h3>{q.label ? `${q.label} limit` : "Storage limit"}</h3>
            <div className="stat-value">
              {Math.round((quotaUsed(q) / n(q.limitBytes)) * 100)}
              <span className="stat-unit">%</span>
            </div>
            <Meter used={quotaUsed(q)} limit={n(q.limitBytes)} label="Storage used" />
            <div className="muted small">
              {b(quotaUsed(q))} of {b(n(q.limitBytes))}
              {q.usedBytes > 0n ? "" : ", whole team"}
              {q.manageUrl && (
                <>
                  {" · "}
                  <a href={q.manageUrl}>Change</a>
                </>
              )}
            </div>
            {q.detail && <div className="muted small">{q.detail}</div>}
          </div>
        ) : null}
      </div>

      <section className="card">
        <div className="section-head">
          <h2 className="card-title">Storage over time</h2>
          <span className="muted small">end of each day</span>
        </div>
        <AreaChart points={hist} format={b} bytesScale emptyBefore={startIdx} label="Storage at the end of each day" />
        <TableView head={["Day", "Stored", "Items"]} rows={u.history.slice(startIdx).map((d) => [longDay(d.day), b(n(d.storage?.bytes ?? 0n)), count(n(d.storage?.items ?? 0n))]).reverse()} />
      </section>

      <div className="grid-pair">
        {!app && (
          <section className="card">
            <h2 className="card-title">By application</h2>
            <BarList
              format={b}
              rows={u.byApplication.map((a) => ({
                key: a.applicationId || "-",
                label: a.applicationId ? a.name : <span className="muted">No application</span>,
                note: `${count(n(a.proofs))} proofs`,
                value: n(a.storage?.bytes ?? 0n),
                onClick: a.applicationId ? () => select(a.applicationId) : undefined,
                title: a.applicationId ? `Show ${a.name} only` : undefined,
              }))}
            />
          </section>
        )}
        <section className="card">
          <h2 className="card-title">By evidence type</h2>
          <SegmentedBar segments={segments} format={b} label="Storage by evidence type" />
          <table className="table compact">
            <tbody>
              {u.byKind.map((k) => (
                <tr key={k.kind}>
                  <td>{kindNames[k.kind] ?? k.kind}</td>
                  <td className="num muted">{count(n(k.storage?.items ?? 0n))} items</td>
                  <td className="num">{b(n(k.storage?.bytes ?? 0n))}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
        <section className="card">
          <h2 className="card-title">By age</h2>
          <BarList
            format={b}
            rows={u.byAge.map((a) => ({ key: `${a.minDays}`, label: ageLabel(a.minDays, a.maxDays), note: `${count(n(a.storage?.items ?? 0n))} items`, value: n(a.storage?.bytes ?? 0n) }))}
          />
        </section>
        <section className="card">
          <h2 className="card-title">By repository</h2>
          <BarList
            format={b}
            empty="No proofs link to a repository."
            rows={u.byRepository.map((r) => ({
              key: r.repository || "-",
              label: r.repository || <span className="muted">No repository</span>,
              value: n(r.storage?.bytes ?? 0n),
            }))}
          />
        </section>
      </div>

      {u.largestProofs.length > 0 && (
        <section className="card flush">
          <h2 className="card-title padded">Largest proofs</h2>
          <table className="table">
            <thead>
              <tr>
                <th>Proof</th>
                <th>Application</th>
                <th className="num">Items</th>
                <th className="num">Stored</th>
              </tr>
            </thead>
            <tbody>
              {u.largestProofs.map((p) => (
                <tr key={p.proofId}>
                  <td>
                    <Link to={`/proofs/${p.proofId}`}>{p.title}</Link>
                  </td>
                  <td className="muted">{p.application || "—"}</td>
                  <td className="num">{count(n(p.storage?.items ?? 0n))}</td>
                  <td className="num nowrap">{b(n(p.storage?.bytes ?? 0n))}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}

      <h2>Activity</h2>
      <section className="card">
        <div className="section-head">
          <h2 className="card-title">Proofs published</h2>
          <span className="muted small">{long ? "per week" : "per day"}</span>
        </div>
        <ColumnChart
          columns={cols}
          format={count}
          label={`Proofs published ${long ? "per week" : "per day"}`}
          detail={(i) => {
            const ds = cols[i].days;
            const p = ds.reduce((s, d) => s + n(d.passed), 0);
            const f = ds.reduce((s, d) => s + n(d.failed), 0);
            const by = ds.reduce((s, d) => s + n(d.bytes), 0);
            return (
              <div className="muted small">
                {p} passed · {f} failed · {b(by)}
              </div>
            );
          }}
        />
        <TableView
          head={[long ? "Week from" : "Day", "Proofs", "Passed", "Failed", "Evidence"]}
          rows={cols
            .filter((c) => c.value > 0)
            .map((c) => [
              long ? longDay(c.days[0].day) : longDay(c.days[0].day),
              count(c.value),
              count(c.days.reduce((s, d) => s + n(d.passed), 0)),
              count(c.days.reduce((s, d) => s + n(d.failed), 0)),
              b(c.days.reduce((s, d) => s + n(d.bytes), 0)),
            ])
            .reverse()}
        />
      </section>
      <div className="grid-pair">
        <section className="card">
          <h2 className="card-title">By agents and people</h2>
          <BarList
            format={count}
            empty="No proofs in this period."
            rows={u.byAuthor.map((a) => {
              const l = authorLabel(a);
              return {
                key: `${a.kind}:${a.id}`,
                label: l.name,
                note: `${l.note} · ${b(n(a.bytes))}`,
                value: n(a.proofs),
                title: `${n(a.passed)} passed, ${n(a.failed)} failed`,
              };
            })}
          />
        </section>
        {!app && (
          <section className="card">
            <h2 className="card-title">By application</h2>
            <BarList
              format={count}
              empty="No proofs in this period."
              rows={u.activityByApplication.map((a) => ({
                key: a.applicationId || "-",
                label: a.applicationId ? a.name : <span className="muted">No application</span>,
                note: `${n(a.passed)} passed · ${b(n(a.bytes))}`,
                value: n(a.proofs),
                onClick: a.applicationId ? () => select(a.applicationId) : undefined,
              }))}
            />
          </section>
        )}
      </div>
    </>
  );
}
