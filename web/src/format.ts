import { ProofStatus, Sensitivity, EnvironmentKind } from "./gen/prova/v1/proof_pb";
import { DataSource, EvidenceKind } from "./gen/prova/v1/evidence_pb";

export const statusLabel: Record<ProofStatus, string> = {
  [ProofStatus.UNSPECIFIED]: "draft",
  [ProofStatus.DRAFT]: "draft",
  [ProofStatus.PASSED]: "passed",
  [ProofStatus.FAILED]: "failed",
  [ProofStatus.BLOCKED]: "blocked",
};

export const envLabel: Record<EnvironmentKind, string> = {
  [EnvironmentKind.UNSPECIFIED]: "",
  [EnvironmentKind.LOCAL]: "local",
  [EnvironmentKind.PREVIEW]: "preview",
  [EnvironmentKind.CI]: "CI",
};

export const kindLabel: Record<EvidenceKind, string> = {
  [EvidenceKind.UNSPECIFIED]: "evidence",
  [EvidenceKind.SCREENSHOT]: "screenshot",
  [EvidenceKind.VIDEO]: "video",
  [EvidenceKind.HTTP_EXCHANGE]: "HTTP exchange",
  [EvidenceKind.LOG]: "log",
  [EvidenceKind.NOTE]: "note",
  [EvidenceKind.FILE]: "file",
};

export const sourceLabel: Record<DataSource, string> = {
  [DataSource.UNSPECIFIED]: "not flagged",
  [DataSource.SYNTHETIC]: "synthetic",
  [DataSource.PRODUCTION]: "production data",
};

export const isSensitive = (s: Sensitivity) => s !== Sensitivity.NON_PRODUCTION;

const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });

export function ago(d?: Date): string {
  if (!d) return "";
  const s = (d.getTime() - Date.now()) / 1000;
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["year", 31536000],
    ["month", 2592000],
    ["day", 86400],
    ["hour", 3600],
    ["minute", 60],
  ];
  for (const [u, n] of units) if (Math.abs(s) >= n) return rtf.format(Math.round(s / n), u);
  return "just now";
}

export function bytes(n: bigint | number): string {
  let v = Number(n);
  for (const u of ["B", "KB", "MB", "GB"]) {
    if (v < 1024 || u === "GB") return `${v < 10 && u !== "B" ? v.toFixed(1) : Math.round(v)} ${u}`;
    v /= 1024;
  }
  return `${v} B`;
}

export const shortSha = (s: string) => s.slice(0, 7);
