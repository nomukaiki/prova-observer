import type { Proof } from "./gen/prova/v1/proof_pb";

// Who a proof waits for (ADR 0056).

/** The people whose review the proof still needs. */
export const waitingNames = (p: Proof) => p.reviewers.filter((r) => r.waiting).map((r) => r.reviewer?.displayName ?? "");

/** "Ana", "Ana and Bob", "Ana, Bob and Carl". */
export const nameList = (names: string[]) => (names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`);

/** The first letters of a name, for its avatar. */
export const initials = (name: string) =>
  name
    .split(/[\s._-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0].toUpperCase())
    .join("");
