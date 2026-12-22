import { useState } from "react";
import { agentEvents, date, errorMessage } from "../api";
import { useAsync } from "../useAsync";
import { ago } from "../format";
import { ErrorBox } from "./ui";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

/** Events for MCP clients (ADR 0051), in Settings > MCP clients: a team admin lets the
 * team's MCP clients subscribe to reviews, comments and proofs ready for review. Members
 * see whether it is on. */
export function AgentEvents({ me }: { me: GetMeResponse }) {
  const isAdmin =
    me.kind === "operator" || (me.kind === "user" && me.role === "owner");
  const got = useAsync(() => agentEvents.getEventSettings({}), []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (got.error) return <ErrorBox error={got.error} />;
  if (!got.data) return null;
  const { available, enabled, subscriptionCount, updatedBy, updateTime } =
    got.data;
  if (!available && !enabled) return null;
  const turn = async (on: boolean) => {
    if (
      !on &&
      subscriptionCount > 0 &&
      !confirm(
        `Turn events off? This ends ${subscriptionCount === 1 ? "1 subscription" : `${subscriptionCount} subscriptions`}. MCP clients must subscribe again if you turn events back on.`,
      )
    )
      return;
    setBusy(true);
    setError("");
    try {
      await agentEvents.setEventSettings({ enabled: on });
      got.reload();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="card auto-connect" id="mcp-events">
      <div className="auto-connect-head">
        <h3>Events</h3>
        <span className={`badge ${enabled ? "on" : ""}`}>
          {enabled ? "On" : "Off"}
        </span>
      </div>
      <p className="muted">
        Let MCP clients subscribe to events, so an agent wakes up when a proof
        is reviewed, someone comments, or a proof is ready for review. Events
        say what happened and to which proof, never what people wrote. Each
        client only hears about proofs it can already read.
      </p>
      <p className="muted small">
        Works with clients that support MCP events, a new part of MCP that is
        still in beta. Prova sends events to the web address the client gives.{" "}
        <a
          href="https://github.com/nomukaiki/prova-observer/blob/main/docs/mcp-events.md"
          target="_blank"
          rel="noreferrer"
        >
          How to use events
        </a>
      </p>
      {enabled && (
        <p className="small">
          {subscriptionCount === 0
            ? "No webhook subscriptions right now."
            : subscriptionCount === 1
              ? "1 webhook subscription right now."
              : `${subscriptionCount} webhook subscriptions right now.`}
          {updatedBy && (
            <span className="muted">
              {" "}
              Turned on by {updatedBy} {ago(date(updateTime))}.
            </span>
          )}
        </p>
      )}
      {isAdmin ? (
        <button
          className={enabled ? "button" : "button primary"}
          disabled={busy}
          onClick={() => turn(!enabled)}
        >
          {enabled ? "Turn off" : "Turn on"}
        </button>
      ) : (
        !enabled && <p className="muted small">Team admins turn this on.</p>
      )}
      {error && <p className="error-text">{error}</p>}
    </div>
  );
}
