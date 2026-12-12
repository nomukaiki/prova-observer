import { useState } from "react";
import { access, errorMessage, slack } from "../api";
import { useAsync } from "../useAsync";
import { navigate, useLocation } from "../router";
import { ErrorBox, Loading } from "./ui";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";
import type { GetSlackSettingsResponse, SlackSubscription } from "../gen/prova/v1/slack_pb";

const docsURL = "https://github.com/nomukaiki/prova-observer/blob/main/docs/slack.md";

/** Slack's mark, for the Add to Slack button. */
export function SlackMark({ size = 14 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 122.8 122.8" aria-hidden>
      <path d="M25.8 77.6c0 7.1-5.8 12.9-12.9 12.9S0 84.7 0 77.6s5.8-12.9 12.9-12.9h12.9v12.9zm6.5 0c0-7.1 5.8-12.9 12.9-12.9s12.9 5.8 12.9 12.9v32.3c0 7.1-5.8 12.9-12.9 12.9s-12.9-5.8-12.9-12.9V77.6z" fill="#e01e5a" />
      <path d="M45.2 25.8c-7.1 0-12.9-5.8-12.9-12.9S38.1 0 45.2 0s12.9 5.8 12.9 12.9v12.9H45.2zm0 6.5c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9H12.9C5.8 58.1 0 52.3 0 45.2s5.8-12.9 12.9-12.9h32.3z" fill="#36c5f0" />
      <path d="M97 45.2c0-7.1 5.8-12.9 12.9-12.9s12.9 5.8 12.9 12.9-5.8 12.9-12.9 12.9H97V45.2zm-6.5 0c0 7.1-5.8 12.9-12.9 12.9s-12.9-5.8-12.9-12.9V12.9C64.7 5.8 70.5 0 77.6 0s12.9 5.8 12.9 12.9v32.3z" fill="#2eb67d" />
      <path d="M77.6 97c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9-12.9-5.8-12.9-12.9V97h12.9zm0-6.5c-7.1 0-12.9-5.8-12.9-12.9s5.8-12.9 12.9-12.9h32.3c7.1 0 12.9 5.8 12.9 12.9s-5.8 12.9-12.9 12.9H77.6z" fill="#ecb22e" />
    </svg>
  );
}

/**
 * Slack settings of one application (appId) or of the team (no appId): the workspace,
 * then the channels and people who hear about the app's new proofs, or about new
 * applications. back is the page Add to Slack returns to.
 */
export function SlackSettings({ appId, appName, me, back }: { appId?: string; appName?: string; me: GetMeResponse; back: string }) {
  const res = useAsync(() => slack.getSlackSettings({ applicationId: appId ?? "" }), [appId]);
  const { query } = useLocation();
  const what = appId ? `new proofs in ${appName}` : "new applications";
  return (
    <section className="slack-settings">
      <div className="section-head">
        <div>
          <h2>Slack</h2>
          <p className="muted">
            {appId
              ? `Channels and people that hear about new proofs in ${appName}.`
              : "Channels and people that hear about new applications. Each application lists who hears about its new proofs in its own Slack settings."}
          </p>
        </div>
      </div>
      {query.get("slack") === "connected" && (
        <div className="banner ok" role="status">
          <strong>Slack is connected.</strong> Pick the channels and people that hear about {what}.{" "}
          <button className="link" onClick={() => navigate(back)}>
            Dismiss
          </button>
        </div>
      )}
      {res.error ? <ErrorBox error={res.error} retry={res.reload} /> : !res.data ? <Loading /> : <Body s={res.data} appId={appId} what={what} me={me} back={back} reload={res.reload} />}
    </section>
  );
}

function Body({ s, appId, what, me, back, reload }: { s: GetSlackSettingsResponse; appId?: string; what: string; me: GetMeResponse; back: string; reload: () => void }) {
  const [error, setError] = useState("");
  const run = async (f: () => Promise<unknown>) => {
    setError("");
    try {
      await f();
      reload();
    } catch (err) {
      setError(errorMessage(err));
    }
  };
  if (!s.available) {
    return (
      <div className="card muted">
        This Prova server has no Slack app yet. <a href={docsURL}>How to set one up</a>.
      </div>
    );
  }
  const ws = s.workspace;
  if (!ws) {
    return (
      <div className="card slack-connect">
        <p>Connect your Slack workspace, then pick the channels and people that hear about {what}. People can also turn on direct messages for themselves.</p>
        {s.canConnect ? (
          <a className="brand-button" href={`${s.connectUrl}?return=${encodeURIComponent(back)}`}>
            <span className="brand-button-mark">
              <SlackMark />
            </span>
            Add to Slack
          </a>
        ) : (
          <p className="muted small">Ask a team admin to connect Slack.</p>
        )}
      </div>
    );
  }
  const channels = s.subscriptions.filter((x) => x.channelId);
  const people = s.subscriptions.filter((x) => x.userId);
  const mine = people.find((x) => x.userId === me.id);
  return (
    <>
      <div className="card slack-workspace">
        <span className="slack-ws-mark">
          <SlackMark size={18} />
        </span>
        <div className="slack-ws-text">
          Connected to{" "}
          <strong>{ws.url ? <a href={ws.url} target="_blank" rel="noreferrer">{ws.name}</a> : ws.name}</strong>
          {ws.connectedBy && <span className="muted small"> · by {ws.connectedBy}</span>}
        </div>
        {s.canConnect && (
          <button
            className="link danger"
            onClick={() => confirm(`Disconnect ${ws.name}? Every application stops posting to Slack, and its channels and people are removed.`) && run(() => slack.disconnectSlack({}))}
          >
            Disconnect
          </button>
        )}
      </div>
      {error && (
        <p className="error-text" role="alert">
          {error}
        </p>
      )}
      <div className="card">
        <h3>Channels</h3>
        <SubList subs={channels} empty="No channels yet." label={(x) => <>#{x.channelName}</>} onRemove={(x) => run(() => slack.removeSlackSubscription({ id: x.id }))} />
        {s.canManage ? <AddChannel appId={appId} taken={channels.map((c) => c.channelId)} run={run} /> : <p className="muted small">Editors of this application add channels.</p>}
      </div>
      <div className="card">
        <h3>People</h3>
        <p className="muted small">Prova sends them a direct message from the Prova app, finding their Slack account by e-mail address.</p>
        <SubList
          subs={people}
          empty="Nobody yet."
          label={(x) => (
            <>
              {x.userName || x.userEmail} <span className="muted small">{x.userEmail}</span>
              {x.userId === me.id && <span className="muted small"> (you)</span>}
            </>
          )}
          onRemove={(x) => run(() => slack.removeSlackSubscription({ id: x.id }))}
        />
        <div className="inline-form">
          {me.kind === "user" &&
            (mine ? (
              <span className="muted small">You get a direct message about {what}.</span>
            ) : (
              <button className="button small primary" onClick={() => run(() => slack.addSlackSubscription({ applicationId: appId ?? "", userId: me.id }))}>
                Notify me in Slack
              </button>
            ))}
          {s.canManage && <AddPerson appId={appId} taken={people.map((p) => p.userId)} me={me} run={run} />}
        </div>
      </div>
    </>
  );
}

function SubList({ subs, empty, label, onRemove }: { subs: SlackSubscription[]; empty: string; label: (x: SlackSubscription) => React.ReactNode; onRemove: (x: SlackSubscription) => void }) {
  if (subs.length === 0) return <p className="muted small">{empty}</p>;
  return (
    <ul className="slack-list">
      {subs.map((x) => (
        <li key={x.id}>
          <span>{label(x)}</span>
          {x.canRemove && (
            <button className="link danger" onClick={() => onRemove(x)}>
              Remove
            </button>
          )}
        </li>
      ))}
    </ul>
  );
}

function AddChannel({ appId, taken, run }: { appId?: string; taken: string[]; run: (f: () => Promise<unknown>) => void }) {
  const list = useAsync(() => slack.listSlackChannels({}), []);
  const [pick, setPick] = useState("");
  if (list.error) return <p className="error-text">{errorMessage(list.error)}</p>;
  const options = list.data?.channels.filter((c) => !taken.includes(c.id)) ?? [];
  return (
    <form
      className="inline-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (pick) run(() => slack.addSlackSubscription({ applicationId: appId ?? "", channelId: pick }).then(() => setPick("")));
      }}
    >
      <select value={pick} onChange={(e) => setPick(e.target.value)} aria-label="Channel" disabled={!list.data}>
        <option value="">{list.data ? "Pick a channel…" : "Loading channels…"}</option>
        {options.map((c) => (
          <option key={c.id} value={c.id}>
            {c.isPrivate ? "🔒 " : "#"}
            {c.name}
          </option>
        ))}
      </select>
      <button className="button small" disabled={!pick}>
        Add channel
      </button>
      <span className="muted small">For a private channel, first invite Prova to it in Slack.</span>
    </form>
  );
}

function AddPerson({ appId, taken, me, run }: { appId?: string; taken: string[]; me: GetMeResponse; run: (f: () => Promise<unknown>) => void }) {
  const team = useAsync(() => access.listMembers({}), []);
  const options = team.data?.members.filter((m) => !taken.includes(m.userId) && m.userId !== me.id) ?? [];
  if (options.length === 0) return null;
  return (
    <select
      value=""
      aria-label="Add a person"
      onChange={(e) => e.target.value && run(() => slack.addSlackSubscription({ applicationId: appId ?? "", userId: e.target.value }))}
    >
      <option value="">Add a person…</option>
      {options.map((m) => (
        <option key={m.userId} value={m.userId}>
          {m.displayName ? `${m.displayName} (${m.email})` : m.email}
        </option>
      ))}
    </select>
  );
}
