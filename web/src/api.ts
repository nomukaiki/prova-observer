import { Code, ConnectError, createClient, type Interceptor } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";

import { ProofService } from "./gen/prova/v1/proof_pb";
import { EvidenceService } from "./gen/prova/v1/evidence_pb";
import { RepositoryService } from "./gen/prova/v1/repository_pb";
import { AccessService } from "./gen/prova/v1/access_pb";
import { ApplicationService } from "./gen/prova/v1/application_pb";
import { UsageService } from "./gen/prova/v1/usage_pb";
import { CommentService } from "./gen/prova/v1/comment_pb";
import { SlackService } from "./gen/prova/v1/slack_pb";
import { ReviewLaneService } from "./gen/prova/v1/lane_pb";
import { EventService } from "./gen/prova/v1/event_pb";
import { trackActions } from "./analytics";

// Browser sessions expose a readable CSRF cookie that unsafe requests echo in X-Prova-CSRF.
function csrfToken(): string {
  for (const part of document.cookie.split(";")) {
    const [k, ...v] = part.trim().split("=");
    if (k === "__Host-prova_csrf" || k === "prova_csrf") return decodeURIComponent(v.join("="));
  }
  return "";
}

const csrf: Interceptor = (next) => async (req) => {
  const t = csrfToken();
  if (t) req.header.set("X-Prova-CSRF", t);
  return next(req);
};

const transport = createConnectTransport({ baseUrl: "/api", interceptors: [csrf, trackActions] });

export const proofs = createClient(ProofService, transport);
export const evidence = createClient(EvidenceService, transport);
export const repos = createClient(RepositoryService, transport);
export const access = createClient(AccessService, transport);
export const applications = createClient(ApplicationService, transport);
export const usage = createClient(UsageService, transport);
export const comments = createClient(CommentService, transport);
export const slack = createClient(SlackService, transport);
export const lanes = createClient(ReviewLaneService, transport);
export const agentEvents = createClient(EventService, transport);

/** The sign-in path when err means "not signed in", otherwise "". */
export function signInPath(err: unknown): string {
  if (err instanceof ConnectError && err.code === Code.Unauthenticated) {
    const p = err.metadata.get("X-Prova-Sign-In") ?? "";
    return p.startsWith("/") && !p.startsWith("//") ? p : "/auth/login";
  }
  return "";
}

export function errorMessage(err: unknown): string {
  if (err instanceof ConnectError) return err.rawMessage || err.message;
  if (err instanceof Error) return err.message;
  return String(err);
}

export function date(ts?: Timestamp): Date | undefined {
  return ts ? timestampDate(ts) : undefined;
}
