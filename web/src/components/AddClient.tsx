import { useState } from "react";
import { Dialog } from "./ui";
import { AgentForm, AgentReady, type Created } from "./AgentSetup";

/** "Add MCP client": pick the coding agent, then get its token and a prompt without it. */
export function AddClientDialog({ mcpUrl, onClose, onCreated }: { mcpUrl: string; onClose: () => void; onCreated: () => void }) {
  const [created, setCreated] = useState<Created>();

  if (created) {
    return (
      <Dialog title={`${created.name} is ready`} onClose={onClose} done wide>
        <AgentReady {...created} mcpUrl={mcpUrl} />
        <div className="dialog-actions">
          <button className="button primary" onClick={onClose}>
            Done
          </button>
        </div>
      </Dialog>
    );
  }

  return (
    <Dialog title="Add MCP client" onClose={onClose} wide>
      <p className="muted">
        Which coding agent should publish proofs? It acts as its own agent, sponsored by you: its proofs show its name, and you can revoke it at any time.
      </p>
      <AgentForm
        onCancel={onClose}
        onCreated={(c) => {
          setCreated(c);
          onCreated();
        }}
      />
      <p className="muted small">
        Clients that support OAuth can also connect to <code>{mcpUrl}</code> directly and sign in, without a token.
      </p>
    </Dialog>
  );
}
