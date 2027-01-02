import { useState } from "react";
import { api } from "./api";
import { errorText } from "./errorText";
import { useTranslation } from "./i18n";
import { TofiIcon } from "./icons";
import type { Run } from "./types";
import "./stop-task.css";

/** Stop the run that owns a computer surface: the same cancel the composer's
 * Stop performs (POST /api/runs/{id}/cancel ends the run and its delegated
 * tasks), scoped to this surface's current task instead of every working run
 * in the conversation. The owner hides it once the run leaves the surface;
 * until then it stays disabled after a successful stop so it cannot fire twice. */
export function StopTaskButton({ runId, name, onStopped, onError }: {
  runId: string;
  /** The Bot running the task, for the accessible name when known. */
  name?: string;
  onStopped?: (run: Run) => void;
  /** Where a failure is shown. Without it the button shows the error itself. */
  onError?: (message: string) => void;
}) {
  const { t } = useTranslation("computer");
  const [busy, setBusy] = useState(false);
  const [stopped, setStopped] = useState(false);
  const [error, setError] = useState("");
  async function stop() {
    if (busy || stopped) return;
    setBusy(true);
    setError("");
    try {
      const run = await api.cancelRun(runId);
      setStopped(true);
      onError?.("");
      onStopped?.(run);
    } catch (cause) {
      const message = errorText(cause);
      if (onError) onError(message);
      else setError(message);
    } finally {
      setBusy(false);
    }
  }
  const label = name ? t("stop_task_named", { name }) : t("stop_task");
  return <>
    <button type="button" className="stop-task" data-stop-task={runId} aria-label={label} title={label}
      disabled={busy || stopped} onClick={event => { event.stopPropagation(); void stop(); }}>
      <TofiIcon name="stop" size={12} variant="filled" />{t("stop_task")}
    </button>
    {error && <span className="stop-task-error" role="alert">{error}</span>}
  </>;
}
