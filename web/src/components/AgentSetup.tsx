import { CopyField, SecretField } from "./ui";

/** A new token for an existing agent: the token and the MCP URL side by side, and a prompt
 * without the token. */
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
