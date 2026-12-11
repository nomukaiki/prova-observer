import { ConnectClient } from "./AddClient";

/** First run: a team with no agents and no proofs is welcomed to connect its coding agent. */
export function Welcome({ mcpUrl, onDone }: { mcpUrl: string; onDone: () => void }) {
  return (
    <div className="welcome">
      <img className="welcome-mark" src="/logo.svg" alt="" width={44} height={44} />
      <h1>Welcome to Prova</h1>
      <p className="lede">Connect your coding agent and it publishes a proof for every pull request.</p>
      <div className="card welcome-card flush">
        <ConnectClient mcpUrl={mcpUrl} onDone={onDone} />
      </div>
    </div>
  );
}
