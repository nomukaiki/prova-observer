import { useState } from "react";
import { access, errorMessage } from "../api";
import { CopyField, Dialog } from "./ui";
import type { CreateAgentResponse } from "../gen/prova/v1/access_pb";

const suggestions = ["Claude", "Claude Code", "Cursor", "Codex", "CI agent"];

/** "Add MCP client": name it, get a token and a prompt to paste into the agent. */
export function AddClientDialog({ mcpUrl, onClose, onCreated }: { mcpUrl: string; onClose: () => void; onCreated: () => void }) {
  const [name, setName] = useState("Claude");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [created, setCreated] = useState<CreateAgentResponse>();

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setCreated(await access.createAgent({ name }));
      onCreated();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  if (created) {
    return (
      <Dialog title={`${created.agent?.name} is ready`} onClose={onClose}>
        <p>
          Paste this prompt into {created.agent?.name}. It connects the Prova MCP server and learns how to publish proofs. The token is shown only once.
        </p>
        <CopyField label="Prompt for your agent" value={created.setupPrompt} multiline secret />
        <details>
          <summary>Configure it by hand instead</summary>
          <CopyField label="MCP server URL" value={mcpUrl} />
          <CopyField label="Token (Authorization: Bearer …)" value={created.token} secret />
        </details>
        <div className="dialog-actions">
          <button className="button primary" onClick={onClose}>
            Done
          </button>
        </div>
      </Dialog>
    );
  }

  return (
    <Dialog title="Add MCP client" onClose={onClose}>
      <form onSubmit={create}>
        <label className="field">
          <span>Name</span>
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required autoFocus />
        </label>
        <div className="chips">
          {suggestions.map((s) => (
            <button type="button" key={s} className={`chip ${s === name ? "on" : ""}`} onClick={() => setName(s)}>
              {s}
            </button>
          ))}
        </div>
        <p className="muted small">
          The client acts as its own agent, sponsored by you: its proofs show its name, and you can revoke it at any time. Clients that support OAuth can
          also connect to <code>{mcpUrl}</code> directly and sign in.
        </p>
        {error && <p className="error-text">{error}</p>}
        <div className="dialog-actions">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={busy || !name.trim()}>
            {busy ? "Creating…" : "Create token"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
