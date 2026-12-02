import { useId, type ReactNode } from "react";
import { Button } from "./ds/Button/Button";
import { useTranslation } from "./i18n";
import "./inline-confirm.css";

export interface InlineConfirmProps {
  /** One plain sentence saying what will happen. The reviewer wrote it; it is shown as that reading, not as verified fact. */
  summary: ReactNode;
  onAnswer: (accepted: boolean) => void;
  busy?: "accept" | "decline" | "cancel" | "remember" | "always";
  disabled?: boolean;
  error?: string;
}

/** Tier two: a moderate, reversible, in-workspace action asks in one line, with no card chrome. Outward-facing, irreversible or paid actions use ApprovalCard. */
export function InlineConfirm({ summary, onAnswer, busy, disabled, error }: InlineConfirmProps) {
  const { t } = useTranslation("tasks");
  const label = useId();
  const locked = disabled || Boolean(busy);
  return <div className="inline-confirm" role="group" aria-labelledby={label} data-testid="inline-confirm">
    <span className="inline-confirm-dot" aria-hidden="true" />
    <span id={label} className="inline-confirm-summary">{summary}</span>
    <span className="inline-confirm-actions">
      <Button variant="ghost" size="sm" disabled={locked} busy={busy === "decline"} onClick={() => onAnswer(false)}>{t("tier.not_now")}</Button>
      <Button variant="secondary" size="sm" disabled={locked} busy={busy === "accept"} onClick={() => onAnswer(true)}>{t("tier.allow")}</Button>
    </span>
    {error && <p className="inline-confirm-error" role="alert">{error}</p>}
  </div>;
}
