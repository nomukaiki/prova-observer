import { createContext, useContext } from "react";

// Review items that come from a review lane (ADR 0044).

/** The names of the proof's lanes by id, for comment threads that come from a lane. */
export const LaneNames = createContext<Record<string, string>>({});

/** The lane (and criterion) a review item comes from, as a pill. */
export function LanePill({ laneId, criterion }: { laneId: string; criterion: string }) {
  const names = useContext(LaneNames);
  if (!laneId) return null;
  return (
    <span className="pill tiny lane-pill" title={criterion ? `Criterion: ${criterion}` : undefined}>
      {names[laneId] ?? "Lane"}
      {criterion && <span className="muted"> · {criterion}</span>}
    </span>
  );
}
