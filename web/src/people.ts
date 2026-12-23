import type { Proof } from "./gen/prova/v1/proof_pb";

// Who a proof waits for (ADR 0056).

/** Whose reviews the proof still needs, one entry for each: "Ana", or "Bob or Carla" when either is enough. */
export function waitingNames(p: Proof): string[] {
  const names = (anyOf: boolean) => p.reviewers.filter((r) => r.waiting && r.anyOf === anyOf).map((r) => r.reviewer?.displayName ?? "");
  const one = names(true);
  return one.length > 0 ? [...names(false), one.join(" or ")] : names(false);
}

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
