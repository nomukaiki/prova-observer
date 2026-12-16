import { useState, type FormEvent } from "react";
import { access, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { ErrorBox, Loading } from "./ui";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

/**
 * Settings > Sancho (ADR 0042): team admins send the team's Prova MCP usage to
 * their own Sancho server with an ingest token, and turn it on or off. Members
 * see whether it is on.
 */
export function SanchoSettings({ me }: { me: GetMeResponse }) {
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const st = useAsync(() => access.getMonitoring({}), []);
  const [token, setToken] = useState("");
  const [endpoint, setEndpoint] = useState("");
  const [connecting, setConnecting] = useState(false);
  const [replacing, setReplacing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  if (st.error) return <ErrorBox error={st.error} retry={st.reload} />;
  if (!st.data) return <Loading />;
  const m = st.data.monitoring;
  const defaultEndpoint = st.data.defaultEndpoint;
  const on = !!m?.enabled;

  const save = async (enabled: boolean, withToken: boolean) => {
    setBusy(true);
    setError("");
    try {
      await access.setMonitoring({
        enabled,
        token: withToken ? token.trim() : "",
        endpoint: withToken ? endpoint.trim() : "",
      });
      setToken("");
      setEndpoint("");
      setConnecting(false);
      setReplacing(false);
      st.reload();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save(true, true);
  };
  const disconnect = async () => {
    if (
      !confirm(
        "Disconnect Sancho? Prova stops sending this team's MCP usage and forgets the token. What Sancho already has stays there.",
      )
    )
      return;
    setError("");
    try {
      await access.disconnectMonitoring({});
      st.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const tokenForm = (
    <form className="sancho-form" onSubmit={submit}>
      <ol className="auto-connect-steps">
        <li>
          In{" "}
          <a
            href={m?.endpoint || endpoint.trim() || defaultEndpoint}
            target="_blank"
            rel="noreferrer"
          >
            Sancho
          </a>
          , add a server for Prova (or open the one you have) and create an
          ingest token.
        </li>
        <li>Paste the token here. Prova checks it with Sancho first.</li>
      </ol>
      <label className="field">
        <span>Ingest token</span>
        <input
          type="password"
          autoComplete="off"
          spellCheck={false}
          value={token}
          onChange={(e) => setToken(e.target.value)}
          placeholder="sancho_…"
        />
      </label>
      <details className="sancho-advanced" open={!!endpoint}>
        <summary>Self-hosted Sancho</summary>
        <label className="field">
          <span>Sancho address</span>
          <input
            type="text"
            inputMode="url"
            value={endpoint}
            onChange={(e) => setEndpoint(e.target.value)}
            placeholder={m?.endpoint || defaultEndpoint}
          />
          <span className="muted small">
            Leave empty for {m?.endpoint || defaultEndpoint}.
          </span>
        </label>
      </details>
      <div className="actions-row">
        <button className="button primary" disabled={busy || !token.trim()}>
          {busy ? "Checking with Sancho…" : m ? "Save token" : "Turn on"}
        </button>
        <button
          type="button"
          className="link"
          onClick={() => {
            setConnecting(false);
            setReplacing(false);
            setToken("");
            setError("");
          }}
        >
          Cancel
        </button>
      </div>
    </form>
  );

  return (
    <section>
      <h2>Sancho</h2>
      <p className="muted">
        <a href="https://sancho.observer" target="_blank" rel="noreferrer">
          Sancho
        </a>{" "}
        shows how agents use Prova's MCP server: which tools they call, the
        errors they hit, how long calls take and which clients they use.
      </p>
      <div className="card sancho">
        <div className="auto-connect-head">
          <img className="sancho-mark" src="/sancho.svg" alt="" width="24" height="24" />
          <h3>Monitoring with Sancho</h3>
          <span className={`badge ${on ? "on" : ""}`}>{on ? "On" : "Off"}</span>
        </div>
        <label className="toggle-row">
          <div>
            <div className="strong">Send this team's MCP usage to Sancho</div>
            <div className="muted small">
              One event per MCP request: the tool, its status and duration, and
              the agent's client. Tool arguments and results are never sent;
              agent and team ids are hashed.
            </div>
          </div>
          <input
            type="checkbox"
            role="switch"
            className="switch"
            aria-label="Send this team's MCP usage to Sancho"
            checked={on || connecting}
            disabled={!isAdmin || busy}
            onChange={(e) => {
              setError("");
              if (!m) setConnecting(e.target.checked);
              else save(e.target.checked, false);
            }}
          />
        </label>
        {m && !replacing && (
          <dl className="sancho-details">
            <dt>Server token</dt>
            <dd>
              <code>{m.tokenHint}…</code>
            </dd>
            <dt>Sancho</dt>
            <dd>
              <a href={m.endpoint} target="_blank" rel="noreferrer">
                {m.endpoint.replace(/^https?:\/\//, "")}
              </a>
            </dd>
            <dt>Changed</dt>
            <dd>
              {ago(date(m.updateTime))}
              {m.updatedBy ? ` by ${m.updatedBy}` : ""}
            </dd>
          </dl>
        )}
        {isAdmin && (connecting || replacing) && tokenForm}
        {isAdmin && m && !replacing && (
          <div className="actions-row">
            <button className="button" onClick={() => setReplacing(true)}>
              Replace token
            </button>
            <button className="link danger" onClick={disconnect}>
              Disconnect
            </button>
          </div>
        )}
        {!isAdmin && !m && (
          <p className="muted small">
            Team admins turn this on with a token from Sancho.
          </p>
        )}
        {error && <p className="error-text">{error}</p>}
      </div>
    </section>
  );
}
