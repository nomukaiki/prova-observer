// Lupa usage analytics (ADR 0059). Only a host that turns it on (api.Options.Lupa) puts Lupa's
// script in the page, so on every other deployment window.lupa is missing and all of this does
// nothing. Addresses here hold team names, proof ids and repository names: Lupa never gets
// one, only the fixed names below and in usePage calls.
import { useEffect } from "react";
import type { Interceptor } from "@connectrpc/connect";
import { ApplicationService, type CreateApplicationRequest } from "./gen/prova/v1/application_pb";
import { AccessService } from "./gen/prova/v1/access_pb";
import { CommentService, type AddCommentRequest } from "./gen/prova/v1/comment_pb";
import { ProofService, ReviewVerdict, type RequestReviewRequest, type ReviewProofRequest } from "./gen/prova/v1/proof_pb";

type Properties = Record<string, string | number | boolean>;

declare global {
  interface Window {
    lupa?: { page(name: string): void; track(name: string, properties?: Properties): void };
  }
}

// Lupa's script runs after this one, so that a slow or blocked Lupa never holds Prova up. The
// page on screen by then is reported as soon as it has loaded.
let shown: string | undefined;
document.querySelector("script[data-write-key]")?.addEventListener("load", () => {
  if (shown) window.lupa?.page(shown);
});

/** Reports a view of the page called name, again whenever the address changes. Names are
 * fixed for good (Lupa ties its numbers and pictures to them) and never hold data. Give
 * undefined while the page is not known yet. */
export function usePage(name: string | undefined) {
  const path = window.location.pathname;
  useEffect(() => {
    if (!name) return;
    shown = name;
    window.lupa?.page(name);
  }, [name, path]);
}

const verdicts: Partial<Record<ReviewVerdict, string>> = {
  [ReviewVerdict.APPROVED]: "approved",
  [ReviewVerdict.CHANGES_REQUESTED]: "changes_requested",
  [ReviewVerdict.REJECTED]: "rejected",
};

/** The action a successful API call stands for, if it is one Lupa counts. Counts and fixed
 * words only: never a name, an address, an id or anything a person typed. */
function actionOf(method: unknown, message: unknown): [string, Properties?] | undefined {
  switch (method) {
    case ProofService.method.reviewProof: {
      const m = message as ReviewProofRequest;
      const verdict = verdicts[m.verdict];
      return verdict ? ["proof_reviewed", { verdict, in_lane: !!m.laneId }] : undefined; // none: an undone review
    }
    case ProofService.method.requestReview: {
      const people = (message as RequestReviewRequest).reviewers.length;
      return people > 0 ? ["review_requested", { people }] : undefined;
    }
    case CommentService.method.addComment: {
      const m = message as AddCommentRequest;
      return ["comment_added", { on: m.parentId ? "thread" : m.evidenceId ? "evidence" : "proof" }];
    }
    case ApplicationService.method.createApplication:
      return ["application_created", { repositories: (message as CreateApplicationRequest).repositories.length }];
    case AccessService.method.createInvitation:
      return ["person_invited"];
  }
}

/** Counts the actions above where they succeed: when the API has answered without an error. */
export const trackActions: Interceptor = (next) => async (req) => {
  const res = await next(req);
  const action = req.stream ? undefined : actionOf(req.method, req.message);
  if (action) window.lupa?.track(...action);
  return res;
};
