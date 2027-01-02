import { useEffect, useState } from "react";
import { api } from "../api";
import { useTranslation } from "../i18n";
import { TofiIcon as Icon } from "../icons";
import type { BackgroundRun } from "../types";

/**
 * Background work this conversation dispatched (delegated runs, volatile
 * subagents): one chip per active run with a cancel button. Polls while
 * mounted; renders nothing when nothing is running out there.
 */
export function BackgroundRuns({ conversationId, onError }: {
  conversationId: string; onError: (message: string) => void;
}) {
  const { t } = useTranslation("chat");
  const [runs, setRuns] = useState<BackgroundRun[]>([]);
  const [pending, setPending] = useState<string>("");

  useEffect(() => {
    let alive = true;
    const load = () => {
      api.backgroundRuns(conversationId)
        .then(next => { if (alive) setRuns(next); })
        .catch(() => { /* status row stays quiet on a failed poll */ });
    };
    load();
    const timer = setInterval(load, 5000);
    return () => { alive = false; clearInterval(timer); };
  }, [conversationId]);

  if (runs.length === 0) return null;

  async function cancel(id: string) {
    setPending(id);
    try {
      await api.cancelRun(id);
      setRuns(current => current.filter(run => run.id !== id));
      onError("");
    } catch {
      onError(t("background.cancel_failed"));
    } finally {
      setPending("");
    }
  }

  return <div className="background-runs">
    {runs.map(run => <span className="background-run-chip" key={run.id}>
      <Icon name="stop" size={12} />
      <span className="background-run-label">{run.title || t("background.working", { name: run.bot_name || "Bot" })}</span>
      <button type="button" className="background-run-cancel" disabled={pending === run.id}
        aria-label={t("background.cancel")} title={t("background.cancel")}
        onClick={() => void cancel(run.id)}>
        <Icon name="close" size={12} />
      </button>
    </span>)}
  </div>;
}
