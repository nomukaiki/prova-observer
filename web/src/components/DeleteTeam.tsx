import { useState } from "react";
import { access, errorMessage } from "../api";
import { bytes } from "../format";
import { useAsync } from "../useAsync";
import { Dialog, ErrorBox, Loading } from "./ui";
import type { GetMeResponse } from "../gen/prova/v1/access_pb";

const plural = (n: number | bigint, one: string, many = one + "s") =>
  `${n.toLocaleString()} ${Number(n) === 1 ? one : many}`;

/** The Danger zone under Settings > Team: team admins delete the team (ADR 0036). The
 * button only opens a dialog; deleting needs the list of what goes, the team's address typed
 * out and an "I understand" tick, and the server checks the typed address again. */
export function DangerZone({ me }: { me: GetMeResponse }) {
  const [open, setOpen] = useState(false);
  return (
    <section className="danger-panel" aria-labelledby="danger-zone">
      <h3 id="danger-zone">Danger zone</h3>
      <div className="danger-row">
        <div>
          <strong>Delete this team</strong>
          <p className="muted">
            Deletes every proof, its evidence and every application, removes
            everyone from the team and disconnects its MCP clients, GitHub and
            Slack.
            {me.teamAddress
              ? " The team's address stops working at once."
              : ""}{" "}
            This cannot be undone.
          </p>
        </div>
        <button
          type="button"
          className="button danger-outline"
          onClick={() => setOpen(true)}
        >
          Delete team…
        </button>
      </div>
      {open && <DeleteTeamDialog me={me} onClose={() => setOpen(false)} />}
    </section>
  );
}

function DeleteTeamDialog({
  me,
  onClose,
}: {
  me: GetMeResponse;
  onClose: () => void;
}) {
  const preview = useAsync(() => access.previewTeamDeletion({}), []);
  const [typed, setTyped] = useState("");
  const [understood, setUnderstood] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState("");
  const p = preview.data;
  const addr = me.teamAddress;
  const shown = addr ? `${addr.prefix}${addr.label}${addr.suffix}` : "";
  const hold = me.teamDeletion?.addressHoldDays ?? 0;
  const matches =
    !!p && typed.trim().toLowerCase() === p.confirmText.trim().toLowerCase();
  const del = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!matches || !understood) return;
    setDeleting(true);
    setError("");
    try {
      const res = await access.deleteTeam({ confirm: typed.trim() });
      window.location.assign(res.redirectUrl || "/");
    } catch (err) {
      setError(errorMessage(err));
      setDeleting(false);
    }
  };
  return (
    <Dialog title={`Delete ${me.teamName}?`} onClose={onClose}>
      {preview.error ? <ErrorBox error={preview.error} /> : null}
      {!p && !preview.error ? <Loading /> : null}
      {p && (
        <form onSubmit={del} className="delete-team">
          <p>
            This deletes the team <strong>{me.teamName}</strong> for good.
            Nobody, not even Prova, can bring it back.
          </p>
          <ul className="delete-list">
            <li>
              <strong>{plural(p.proofs, "proof")}</strong>, with{" "}
              {bytes(p.evidenceBytes)} of screenshots, videos and other
              evidence, the trash included.
            </li>
            <li>
              <strong>{plural(p.applications, "application")}</strong> with
              their settings, and every review comment.
            </li>
            <li>
              <strong>{plural(p.people, "person", "people")}</strong>{" "}
              {p.people === 1
                ? "(you) loses access."
                : "lose access, you included."}{" "}
              Prova accounts and their other teams stay.
            </li>
            <li>
              <strong>{plural(p.mcpClients, "MCP client")}</strong>
              {p.apiTokens > 0
                ? ` and ${plural(p.apiTokens, "API token")}`
                : ""}{" "}
              stop working.
            </li>
            {(p.repositories > 0 || p.githubAccounts.length > 0) && (
              <li>
                <strong>GitHub</strong>:{" "}
                {plural(p.repositories, "repository", "repositories")}{" "}
                {p.githubAccounts.length > 0
                  ? `and the App on ${p.githubAccounts.join(", ")} are unlinked. The App stays installed on GitHub until you uninstall it there.`
                  : "are forgotten."}
              </li>
            )}
            {p.slackWorkspace && (
              <li>
                <strong>Slack</strong>: {p.slackWorkspace} is disconnected and
                its notifications stop.
              </li>
            )}
            {addr && (
              <li>
                <strong>{shown}</strong> stops working at once: links in pull
                requests, Slack and bookmarks lead nowhere.
                {hold > 0
                  ? ` Nobody else can take the address for ${hold} days.`
                  : ""}
              </li>
            )}
          </ul>
          <label className="field">
            <span>
              Type <code>{p.confirmText}</code> to confirm
            </span>
            <input
              className="confirm-input"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              aria-invalid={typed !== "" && !matches}
            />
          </label>
          <label className="check">
            <input
              type="checkbox"
              checked={understood}
              onChange={(e) => setUnderstood(e.target.checked)}
            />
            I understand that the team and everything in it is deleted for good.
          </label>
          {error && <p className="error-text">{error}</p>}
          <div className="dialog-actions">
            <button type="button" className="button" onClick={onClose}>
              Cancel
            </button>
            <button
              className="button danger"
              disabled={!matches || !understood || deleting}
            >
              {deleting ? "Deleting…" : "Delete this team"}
            </button>
          </div>
        </form>
      )}
    </Dialog>
  );
}
