import { useEffect, useRef, useState, type FormEvent } from "react";
import { access, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { ClientIcon } from "./ClientIcon";
import { ErrorBox } from "./ui";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

/** Claude auto-connect (ADR 0040), in Settings > MCP clients: a team admin pastes the
 * issuer URL that Claude's auto-connect setup shows, and Claude then signs the team's
 * people in to Prova without the consent screen. Members see whether it is on. */
export function ClaudeAutoConnect({ me }: { me: GetMeResponse }) {
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const list = useAsync(() => access.listTrustedIssuers({}), []);
  const [issuer, setIssuer] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const ref = useRef<HTMLDivElement>(null);
  // The Claude pane of Add MCP client links here.
  useEffect(() => {
    if (window.location.hash === "#claude-auto-connect" && list.data)
      ref.current?.scrollIntoView({ block: "start" });
  }, [list.data]);
  const add = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await access.addTrustedIssuer({ issuer });
      setIssuer("");
      list.reload();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  const remove = async (iss: string) => {
    if (
      !confirm(
        "Stop trusting this Claude organization? Its people sign in to Prova the usual way again. Connections Claude already made keep working for up to an hour.",
      )
    )
      return;
    setError("");
    try {
      await access.removeTrustedIssuer({ issuer: iss });
      list.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  if (list.error) return <ErrorBox error={list.error} />;
  if (!list.data) return null;
  const issuers = list.data.issuers;
  return (
    <div className="card auto-connect" id="claude-auto-connect" ref={ref}>
      <div className="auto-connect-head">
        <span className="client-icon" aria-hidden>
          <ClientIcon id="claude" />
        </span>
        <h3>Claude auto-connect</h3>
        <span className={`badge ${issuers.length ? "on" : ""}`}>
          {issuers.length ? "On" : "Off"}
        </span>
      </div>
      <p className="muted">
        On a Claude Team or Enterprise plan, a Claude owner can connect everyone
        in their organization at once. Claude then signs each person in to Prova
        as their own MCP client, with no sign-in screen. It works for people in
        this team, matched by their verified e-mail address.
      </p>
      {isAdmin && (
        <ol className="auto-connect-steps">
          <li>
            In Claude, open the Prova connector in your organization&apos;s
            connector settings, choose <strong>Set up</strong> on the{" "}
            <strong>Auto-connect</strong> row and keep <strong>Claude</strong>{" "}
            as the identity source.
          </li>
          <li>
            Copy the URL Claude shows and add it below. Leave{" "}
            <strong>Tenant ID</strong> empty: this team&apos;s own address
            already tells Prova which team it is.
          </li>
          <li>
            Back in Claude, select <strong>Continue</strong>, then{" "}
            <strong>Test connection</strong>.
          </li>
        </ol>
      )}
      {issuers.length > 0 && (
        <ul className="issuer-list" aria-label="Trusted Claude organizations">
          {issuers.map((t) => (
            <li key={t.issuer}>
              <div>
                <code>{t.issuer}</code>
                <span className="muted small">
                  Added {ago(date(t.createTime))}
                  {t.createdBy ? ` by ${t.createdBy}` : ""}
                </span>
              </div>
              {isAdmin && (
                <button
                  className="link danger"
                  onClick={() => remove(t.issuer)}
                >
                  Remove
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {isAdmin ? (
        <form className="inline-form" onSubmit={add}>
          <input
            type="text"
            inputMode="url"
            value={issuer}
            onChange={(e) => setIssuer(e.target.value)}
            placeholder="https://identity.anthropic.com/issuers/iss_…"
            aria-label="Claude issuer URL"
          />
          <button className="button primary" disabled={busy || !issuer.trim()}>
            {issuers.length ? "Add another" : "Turn on"}
          </button>
        </form>
      ) : (
        issuers.length === 0 && (
          <p className="muted small">
            Team admins turn this on with the URL from Claude.
          </p>
        )
      )}
      {error && <p className="error-text">{error}</p>}
    </div>
  );
}
