import type { Question } from "./questionTimeline";

/** GET /api/approvals/queue payload (see approval_queue.go, PR #296). */
export interface ApprovalQueueData {
  pending: Question[];
  recap: {
    since?: string;
    expired: Question[];
    approved: number;
    denied: number;
  };
}

/** One entry of POST /api/approvals/batch results; a stale card fails alone. */
export interface ApprovalBatchResult {
  question_id: string;
  ok: boolean;
  question?: Question;
  error?: string;
}

export const APPROVAL_QUEUE_SINCE_KEY = "tofi.approvalQueue.since";

/** Decisions for the batch endpoint, in queue order (oldest first). */
export function batchDecisions(pending: Question[], selected: ReadonlySet<string>, value: boolean) {
  return pending.filter((q) => selected.has(q.question_id)).map((q) => ({ question_id: q.question_id, value }));
}

/** Pending cards left after a batch: decided ones drop, failed ones stay. */
export function remainingAfterBatch(pending: Question[], results: ApprovalBatchResult[]) {
  const decided = new Set(results.filter((r) => r.ok).map((r) => r.question_id));
  return pending.filter((q) => !decided.has(q.question_id));
}

/** True when the recap has anything worth a line in the panel. */
export function recapHasNews(recap: ApprovalQueueData["recap"] | undefined) {
  return Boolean(recap && (recap.expired.length > 0 || recap.approved > 0 || recap.denied > 0));
}
