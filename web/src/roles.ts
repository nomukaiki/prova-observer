import type { GetMeResponse } from "./gen/prova/v1/access_pb";

/** What a person may do (ADR 0052), as GetMe lists it. The API enforces it; the UI only
 * hides what would be refused. */
export type Permission = "read" | "comment" | "review" | "publish" | "apps" | "clients" | "all_clients" | "ci" | "team";

export const can = (me: GetMeResponse, p: Permission) => me.permissions.includes(p);

/** The team roles, lowest first. */
export const teamRoles = [
  { value: "viewer", label: "Viewer", hint: "Reads proofs and comments on them" },
  { value: "reviewer", label: "Reviewer", hint: "Also approves, rejects and closes proofs" },
  { value: "member", label: "Member", hint: "Also publishes proofs and sets up applications" },
  { value: "owner", label: "Admin", hint: "Also manages people, integrations, and everyone's MCP clients and tokens" },
];

export const teamRoleLabel = (role: string) => teamRoles.find((r) => r.value === role)?.label ?? "";

/** What an MCP client may do (ADR 0043): build proofs, review other clients' proofs, or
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

/** Review item severities and categories (ADR 0043), indexed by their enum values. */
export const severityLabels = ["", "Blocker", "Major", "Minor"];
export const categoryLabels = ["", "Flow", "Visual", "Copy", "Accessibility", "Other"];
