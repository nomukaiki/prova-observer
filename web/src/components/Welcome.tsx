import { useState } from "react";
import { AgentForm, AgentReady, type Created } from "./AgentSetup";
import { DoneMark } from "./ui";

/** First run: a team with no agents and no proofs is welcomed to connect its coding agent. */
export function Welcome({ mcpUrl, onDone }: { mcpUrl: string; onDone: () => void }) {
  const [created, setCreated] = useState<Created>();
  return (
    <div className="welcome">
      <img className="welcome-mark" src="/logo.svg" alt="" width={44} height={44} />
      <h1>Welcome to Prova</h1>
      <p className="lede">Connect your coding agent and it publishes a proof for every pull request.</p>
      <div className="card welcome-card">
        {created ? (
          <>
            <h2 className="welcome-title">
              <DoneMark /> {created.name} is ready
            </h2>
            <AgentReady {...created} mcpUrl={mcpUrl} />
            <div className="dialog-actions">
              <button className="button primary" onClick={onDone}>
                Done
              </button>
            </div>
          </>
        ) : (
          <>
            <h2 className="welcome-title">Which coding agent do you use?</h2>
            <AgentForm onCreated={setCreated} submitLabel="Continue" />
          </>
        )}
      </div>
    </div>
  );
}
