/** What an MCP client may do (ADR 0042): build proofs, review other clients' proofs, or
 * both. Its sponsor or a team admin changes it in Settings > MCP clients. */
export const roleChoices = [
  { value: "builder", label: "Builder", roles: ["builder"], hint: "Creates proofs and evidence" },
  { value: "reviewer", label: "Reviewer", roles: ["reviewer"], hint: "Reviews proofs other clients built" },
  { value: "both", label: "Builder and reviewer", roles: ["builder", "reviewer"], hint: "Never reviews its own proofs" },
];

export function roleValue(roles: string[]): string {
  const b = roles.includes("builder"),
    r = roles.includes("reviewer");
  return b && r ? "both" : r ? "reviewer" : "builder";
}

/** Review item severities and categories (ADR 0042), indexed by their enum values. */
export const severityLabels = ["", "Blocker", "Major", "Minor"];
export const categoryLabels = ["", "Flow", "Visual", "Copy", "Accessibility", "Other"];
