import { useTranslation } from "../i18n";
import { Banner } from "../ds/Banner/Banner";
import { Button } from "../ds/Button/Button";
import type { TaskIssueView } from "../taskIssuePresentation";
import "./chat-error-banner.css";

/**
 * The one error surface above the composer. Everything that used to stack in the conversation —
 * the per-request error Notice at the foot of the list, the history-load Notices at its head, the
 * status-read line, and one card per attempt for an account-level fault — resolves to a single
 * slot here, by priority: the result of the person's latest action first (dismissible, so it can
 * give way), then the account fault that blocks every future run, then older-history loading,
 * then status reads. The kept card in the conversation remains the historical record.
 */
export type ChatErrorSlot =
  | { kind: "error"; message: string }
  | { kind: "global"; issue: TaskIssueView; count: number }
  | { kind: "boundary" }
  | { kind: "history"; message: string }
  | { kind: "status" };

export function pickChatErrorSlot(input: {
  error: string;
  /** The proxy-challenge notice is up: it already names the failure, the per-request box stays hidden. */
  proxyChallenged: boolean;
  globalIssue: { issue: TaskIssueView; count: number } | null;
  boundaryError: boolean;
  historyError: string;
  statusError: boolean;
}): ChatErrorSlot | null {
  if (input.error && !input.proxyChallenged) return { kind: "error", message: input.error };
  if (input.globalIssue) return { kind: "global", issue: input.globalIssue.issue, count: input.globalIssue.count };
  if (input.boundaryError) return { kind: "boundary" };
  if (input.historyError) return { kind: "history", message: input.historyError };
  if (input.statusError) return { kind: "status" };
  return null;
}

export function ChatErrorBanner({ slot, onDismissError, onRetryBoundary, onRetryHistory, loadingOlder, onRefreshStatus }: {
  slot: ChatErrorSlot;
  onDismissError: () => void;
  onRetryBoundary: () => void;
  onRetryHistory: () => void;
  loadingOlder: boolean;
  onRefreshStatus: () => void;
}) {
  const { t } = useTranslation(["chat", "tasks", "common"]);
  if (slot.kind === "error") {
    return <Banner tone="error" className="chat-error-banner error-banner" action={<Button variant="ghost" size="sm" onClick={onDismissError}>{t("common:ds.dismiss")}</Button>}>
      {slot.message}
    </Banner>;
  }
  if (slot.kind === "global") {
    const { issue, count } = slot;
    // The same route the issue card uses: model settings, where the sign-in is repaired.
    const action = issue.action === "open_codex"
      ? <Button variant="ghost" size="sm" onClick={() => window.dispatchEvent(new Event("tofi:open-codex-settings"))}>{issue.actionLabel}</Button>
      : undefined;
    return <Banner tone="error" className="chat-error-banner" title={issue.title} action={action} more={
      <details className="chat-error-details">
        <summary>{t("common:ds.details")}</summary>
        {issue.facts.map((fact, index) => <p key={index}>{fact}</p>)}
        {issue.secondary.map((cause, index) => <p key={`secondary-${index}`}>{cause}</p>)}
      </details>
    }>
      {count > 1 ? t("tasks:issue.banner_repeated", { count }) : issue.facts[0]}
    </Banner>;
  }
  if (slot.kind === "boundary") {
    return <Banner tone="error" className="chat-error-banner history-error" action={<Button variant="ghost" size="sm" onClick={onRetryBoundary}>{t("common:action.retry")}</Button>}>
      {t("chat:history.boundary_failed")}
    </Banner>;
  }
  if (slot.kind === "history") {
    return <Banner tone="error" className="chat-error-banner history-error history-error-older" action={<Button variant="ghost" size="sm" onClick={onRetryHistory} disabled={loadingOlder}>{loadingOlder ? t("chat:action.retrying") : t("common:action.retry")}</Button>}>
      {t("chat:history.older_failed", { error: slot.message })}
    </Banner>;
  }
  return <Banner tone="error" className="chat-error-banner" action={<Button variant="ghost" size="sm" onClick={onRefreshStatus}>{t("tasks:issue.action.refresh_status")}</Button>}>
    {t("tasks:issue.status_unavailable")}
  </Banner>;
}
