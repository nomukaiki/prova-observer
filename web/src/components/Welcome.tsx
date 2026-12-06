import { useState } from "react";
import { AgentForm, AgentReady, type Created } from "./AgentSetup";
import { DoneMark, Link } from "./ui";

/** First run: a team with no agents and no proofs is welcomed to connect its coding agent. */
export function Welcome({ mcpUrl, onDone }: { mcpUrl: string; onDone: () => void }) {
  const [created, setCreated] = useState<Created>();
  const step = created ? 2 : 1;
  return (
    <div className="welcome">
      <img className="welcome-mark" src="/logo.svg" alt="" width={44} height={44} />
      <h1>Welcome to Prova</h1>
      <p className="lede">
        Prova keeps the evidence that a change works. Connect your coding agent and it records a proof for every pull request: the scenario it ran and
        what it saw, signed with its name.
      </p>
      <div className="card welcome-card">
        <ol className="stepper" aria-label="Setup steps">
          <li className={step > 1 ? "done" : "current"}>
            <span className="stepper-n">{step > 1 ? <DoneMark /> : 1}</span> Choose your agent
          </li>
          <li className={step === 2 ? "current" : ""}>
            <span className="stepper-n">2</span> Give it its token
          </li>
          <li className={step === 2 ? "current" : ""}>
            <span className="stepper-n">3</span> Paste the prompt
          </li>
        </ol>
        {created ? (
          <>
            <h2 className="welcome-title">
              <DoneMark /> {created.name} is ready
            </h2>
            <AgentReady {...created} mcpUrl={mcpUrl} start={2} />
            <p className="muted small">
              Once connected, ask {created.name} to prove a change on a pull request. Its proofs appear here and on the pull request.
            </p>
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
      <p className="muted small center">
        Proving changes in CI instead? Trust a GitHub Actions workflow in <Link to="/settings">Settings</Link>; it needs no token.
      </p>
    </div>
  );
}
