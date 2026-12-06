import { useState } from "react";
import { access, errorMessage } from "../api";
import { CopyField, SecretField } from "./ui";

/** Coding agents with exact setup steps in the prompt; anything else is "Other agent". */
const agents = [
  { name: "Claude Code", mono: "CC" },
  { name: "Codex", mono: "Cx" },
  { name: "Cursor", mono: "Cu" },
  { name: "GitHub Copilot", mono: "GH" },
  { name: "Gemini CLI", mono: "Ge" },
] as const;

const OTHER = "other";

/** Large tiles to pick the coding agent, plus "Other agent" with a name of your own. */
function AgentPicker({ choice, setChoice, custom, setCustom }: { choice: string; setChoice: (c: string) => void; custom: string; setCustom: (c: string) => void }) {
  return (
    <>
      <div className="agent-grid" role="radiogroup" aria-label="Coding agent">
        {agents.map((a) => (
          <button type="button" role="radio" aria-checked={choice === a.name} key={a.name} className={`agent-tile ${choice === a.name ? "on" : ""}`} onClick={() => setChoice(a.name)}>
            <span className="agent-mono" aria-hidden>
              {a.mono}
            </span>
            <span className="agent-name">{a.name}</span>
          </button>
        ))}
        <button type="button" role="radio" aria-checked={choice === OTHER} className={`agent-tile ${choice === OTHER ? "on" : ""}`} onClick={() => setChoice(OTHER)}>
          <span className="agent-mono other" aria-hidden>
            +
          </span>
          <span className="agent-name">Other agent</span>
        </button>
      </div>
      {choice === OTHER && (
        <label className="field">
          <span>Agent name</span>
          <input value={custom} onChange={(e) => setCustom(e.target.value)} maxLength={100} placeholder="e.g. Aider, Windsurf, review bot" required autoFocus />
        </label>
      )}
    </>
  );
}

/** Once the agent exists: its token and the MCP URL side by side, and a prompt without the token. */
export function AgentReady({ token, prompt, mcpUrl }: { token: string; prompt: string; mcpUrl: string }) {
  return (
    <div className="agent-ready">
      <p className="muted">Copy the prompt into your coding agent to finish setup. The token is shown only once.</p>
      <div className="field-row">
        <SecretField label="PROVA_TOKEN" value={token} />
        <CopyField label="MCP server" value={mcpUrl} />
      </div>
      <CopyField label="Prompt" value={prompt} multiline />
    </div>
  );
}

export type Created = { name: string; token: string; prompt: string };

/** Pick an agent and create it; the caller shows AgentReady with the result. */
export function AgentForm({ onCreated, onCancel, submitLabel = "Create token" }: { onCreated: (c: Created) => void; onCancel?: () => void; submitLabel?: string }) {
  const [choice, setChoice] = useState<string>(agents[0].name);
  const [custom, setCustom] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const name = (choice === OTHER ? custom : choice).trim();

  const create = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const res = await access.createAgent({ name });
      onCreated({ name: res.agent?.name ?? name, token: res.token, prompt: res.setupPrompt });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={create}>
      <AgentPicker choice={choice} setChoice={setChoice} custom={custom} setCustom={setCustom} />
      {error && <p className="error-text">{error}</p>}
      <div className="dialog-actions">
        {onCancel && (
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
        )}
        <button className="button primary" disabled={busy || !name}>
          {busy ? "Creating…" : submitLabel}
        </button>
      </div>
    </form>
  );
}
