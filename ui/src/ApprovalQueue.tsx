import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "./api";
import { APPROVAL_QUEUE_SINCE_KEY, batchDecisions, recapHasNews, remainingAfterBatch, type ApprovalQueueData } from "./approvalQueue";
import { useTranslation } from "./i18n";
import { Button } from "./ds/Button/Button";
import { SidebarRow } from "./ds/SidebarRow/SidebarRow";
import "./approval-queue.css";

const POLL_MS = 10_000;

/**
 * "N things waiting for you": the cross-conversation approval queue.
 * Polls GET /api/approvals/queue with the last-seen watermark so the panel
 * can recap what expired or was decided while the person was away, and
 * decides in batch through POST /api/approvals/batch. Renders nothing when
 * nothing is pending, so the sidebar stays quiet.
 */
export function ApprovalQueueEntry({ compact }: { compact?: boolean }) {
  const { t } = useTranslation("tasks");
  const [data, setData] = useState<ApprovalQueueData | null>(null);
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const openRef = useRef(false);
  openRef.current = open;

  const load = useCallback(async () => {
    try {
      const since = localStorage.getItem(APPROVAL_QUEUE_SINCE_KEY) ?? undefined;
      const queue = await api.approvalQueue(since);
      setData(queue);
      setSelected((prev) => new Set([...prev].filter((id) => queue.pending.some((q) => q.question_id === id))));
    } catch {
      // A failed poll keeps the last known queue; the next poll recovers.
    }
  }, []);

  useEffect(() => {
    void load();
    const timer = setInterval(() => { if (!document.hidden) void load(); }, POLL_MS);
    return () => clearInterval(timer);
  }, [load]);

  const close = useCallback(() => {
    setOpen(false);
    // The recap is seen; move the watermark so it is not repeated.
    localStorage.setItem(APPROVAL_QUEUE_SINCE_KEY, new Date().toISOString());
    void load();
  }, [load]);

  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape") close(); };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open, close]);

  const decide = async (value: boolean) => {
    if (!data || busy) return;
    const decisions = batchDecisions(data.pending, selected, value);
    if (!decisions.length) return;
    setBusy(true);
    setError("");
    try {
      const { results } = await api.approvalBatch(decisions);
      const remaining = remainingAfterBatch(data.pending, results);
      setData({ ...data, pending: remaining });
      setSelected(new Set());
      if (results.some((r) => !r.ok)) setError(t("approval_queue.partial_failed"));
      if (!remaining.length) close(); else void load();
    } catch {
      setError(t("approval_queue.failed"));
    } finally {
      setBusy(false);
    }
  };

  const pending = data?.pending ?? [];
  if (!pending.length && !open) return null;

  const allSelected = pending.length > 0 && selected.size === pending.length;
  const toggleAll = () => setSelected(allSelected ? new Set() : new Set(pending.map((q) => q.question_id)));
  const toggle = (id: string) => setSelected((prev) => {
    const next = new Set(prev);
    if (next.has(id)) next.delete(id); else next.add(id);
    return next;
  });

  return <>
    <SidebarRow as="button" compact={compact} icon="shield-check" count={pending.length}
      label={t("approval_queue.entry", { count: pending.length })}
      aria-haspopup="dialog" aria-expanded={open}
      onClick={() => { setOpen(true); void load(); }} />
    {open && <div className="approval-queue-backdrop" onClick={close}>
      <section className="approval-queue-panel" role="dialog" aria-modal="true" aria-label={t("approval_queue.title")} onClick={(event) => event.stopPropagation()}>
        <header className="approval-queue-head">
          <h2>{t("approval_queue.title")}</h2>
          <Button variant="ghost" size="sm" onClick={close}>{t("approval_queue.close")}</Button>
        </header>
        {recapHasNews(data?.recap) && <p className="approval-queue-recap">
          {t("approval_queue.recap", { expired: data!.recap.expired.length, approved: data!.recap.approved, denied: data!.recap.denied })}
        </p>}
        {error && <p className="approval-queue-error" role="alert">{error}</p>}
        {pending.length === 0
          ? <p className="approval-queue-empty">{t("approval_queue.empty")}</p>
          : <>
            <label className="approval-queue-select-all">
              <input type="checkbox" checked={allSelected} onChange={toggleAll} />
              {t("approval_queue.select_all")}
            </label>
            <ul className="approval-queue-list">
              {pending.map((q) => <li key={q.question_id} className="approval-queue-item">
                <label>
                  <input type="checkbox" checked={selected.has(q.question_id)} onChange={() => toggle(q.question_id)} />
                  <span className="approval-queue-item-main">
                    <span className="approval-queue-item-title">{q.approval?.action || q.question}</span>
                    {(q.approval?.target || q.target) && <span className="approval-queue-item-meta">{q.approval?.target || q.target}</span>}
                    {q.approval?.impact && <span className="approval-queue-item-meta">{q.approval.impact}</span>}
                    {q.expires_at && <span className="approval-queue-item-meta">{t("approval_queue.expires", { time: new Date(q.expires_at).toLocaleString() })}</span>}
                  </span>
                </label>
              </li>)}
            </ul>
            <footer className="approval-queue-actions">
              <Button variant="danger" disabled={busy || selected.size === 0} onClick={() => void decide(false)}>{t("approval_queue.decline_selected", { count: selected.size })}</Button>
              <Button variant="primary" disabled={busy || selected.size === 0} onClick={() => void decide(true)}>{t("approval_queue.approve_selected", { count: selected.size })}</Button>
            </footer>
          </>}
      </section>
    </div>}
  </>;
}
