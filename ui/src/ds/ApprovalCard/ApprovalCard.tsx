import { Fragment, type ReactNode } from "react";
import { useTranslation } from "../../i18n";
import { Button } from "../Button/Button";
import { Icon, type IconName } from "../Icon/Icon";
import { cx } from "../cx";
import "../shared.css";
import "./ApprovalCard.css";

export type ApprovalResolved = {
  /** The decision, as a stamp. Left out when nobody decided (expired, cancelled): the footer is then one plain line. */
  label?: ReactNode;
  /** A small mark before a plain line. */
  icon?: IconName;
  /** A few words of why. */
  reason?: ReactNode;
  declined?: boolean;
  /** Just decided: the stamp presses in once. */
  fresh?: boolean;
};

export type ApprovalCardProps = {
  title: string;
  /** Defaults to "Needs you". */
  eyebrow?: ReactNode;
  /** Server-checked facts as [label, value, mono]. They come from the server, not from the Bot's words. */
  facts?: Array<[string, ReactNode, boolean?]>;
  /** The Bot's note. */
  children?: ReactNode;
  approveLabel?: string;
  /** Offer Remember only for actions that are safe to repeat. */
  rememberLabel?: string;
  declineLabel?: string;
  onApprove?: () => void;
  onRemember?: () => void;
  onDecline?: () => void;
  /** After a decision: the actions give way to one stamped line. */
  resolved?: ApprovalResolved;
  className?: string;
  /** The head's mark; defaults to the shield. */
  icon?: IconName;
  /** The primary action's icon; defaults to the check. */
  approveIcon?: IconName;
  /** A picture of the thing asked about (the Bot computer's screen), between the head and the facts. */
  media?: ReactNode;
  /** The answer is in flight: the three actions are disabled. */
  busy?: boolean;
  /** A line under the actions: what went wrong with the answer. */
  note?: ReactNode;
};

/** A request that needs the person: the facts the server built in a sunk block, the Bot's words under them, then the actions.
 *  Open, it carries the ink edge and the hard shadow of what waits for you (S2); resolved, it settles to a plain note. */
export function ApprovalCard({ title, eyebrow, facts, children, approveLabel, rememberLabel, declineLabel, onApprove, onRemember, onDecline, resolved, className, icon, approveIcon, media, busy, note }: ApprovalCardProps) {
  const { t } = useTranslation();
  return <section className={cx("tb-approval", resolved && "is-resolved", className)} aria-label={title}>
    <header className="tb-approval-head">
      <span className="tb-approval-mark"><Icon name={icon ?? "shield-check"} size={20} /></span>
      <div>{(eyebrow ?? (resolved ? null : t("ds.needsYou"))) && <div className="tb-eyebrow">{eyebrow ?? t("ds.needsYou")}</div>}<h3 className="tb-approval-title">{title}</h3></div>
    </header>
    {media ?? null}
    {facts ? <dl className="tb-facts">{facts.map(([label, value, mono], index) => <Fragment key={index}><dt>{label}</dt><dd className={mono ? "tb-mono" : undefined}>{value}</dd></Fragment>)}</dl> : null}
    {children ? <div className="tb-approval-note">{children}</div> : null}
    {resolved
      ? <footer className={cx("tb-approval-done", resolved.declined && "is-declined", resolved.fresh && "is-fresh", resolved.label == null && "is-plain")}>{resolved.label != null ? <b className="tb-stamp">{resolved.label}</b> : null}{resolved.icon ? <Icon name={resolved.icon} size={14} /> : null}{resolved.reason ? <span>{resolved.reason}</span> : null}</footer>
      : <footer className="tb-approval-actions">
        <Button variant="primary" icon={approveIcon ?? "check"} disabled={busy} onClick={onApprove}>{approveLabel ?? t("ds.approve")}</Button>
        {rememberLabel ? <Button variant="secondary" disabled={busy} onClick={onRemember}>{rememberLabel}</Button> : null}
        <Button variant="ghost" disabled={busy} onClick={onDecline}>{declineLabel ?? t("ds.decline")}</Button>
      </footer>}
    {note ?? null}
  </section>;
}
