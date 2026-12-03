import { createContext, useContext, useRef, useState } from "react";
import { Button } from "../ds/Button/Button";
import { TofiIcon } from "../icons";
import { Tag } from "../ds/Tag/Tag";
import { Disclosure } from "../InteractionPrimitives";
import { memoryDisplay } from "../displayMetadata";
import { useTranslation } from "../i18n";
import type { Memory } from "../types";
import "./memory-marker.css";

/** What the chat needs from the workspace to draw and act on a run's memory markers. */
export interface MemoryMarkState {
  memories: Memory[];
  /** Deletes the memory the Bot just saved. */
  undo: (id: string) => Promise<void>;
  open: (id: string) => void;
}
export const MemoryMarkContext = createContext<MemoryMarkState | null>(null);

type Status = "idle" | "undoing" | "undone" | "failed";

/**
 * A quiet line under a Bot's last reply of a run: what it saved to memory during that run, with Undo.
 * It keeps no state of its own beyond the undo attempt: the memory list is the truth, a memory that left it is "removed",
 * and one that was edited since is no longer safe to undo. Remembers what it saw, so an undone memory stays named.
 */
export function MemoryMarker({ runId }: { runId: string }) {
  const { t } = useTranslation("chat");
  const ctx = useContext(MemoryMarkContext);
  const seen = useRef(new Map<string, Memory>());
  const [status, setStatus] = useState<Record<string, Status>>({});
  if (!ctx) return null;
  for (const memory of ctx.memories) if (memory.source_run_id === runId) seen.current.set(memory.id, memory);
  const entries = [...seen.current.values()];
  if (!entries.length) return null;
  const live = new Map(ctx.memories.map(memory => [memory.id, memory]));
  const undo = async (memory: Memory) => {
    setStatus(current => ({ ...current, [memory.id]: "undoing" }));
    try { await ctx.undo(memory.id); setStatus(current => ({ ...current, [memory.id]: "undone" })); }
    catch { setStatus(current => ({ ...current, [memory.id]: "failed" })); }
  };
  const row = (memory: Memory) => {
    const current = live.get(memory.id);
    const title = memoryDisplay(current ?? memory).title;
    const state = status[memory.id] ?? "idle";
    const scope = <Tag>{t(`memoryMarker.scope.${(current ?? memory).scope}`)}</Tag>;
    if (state === "undone") return <span role="status">{t("memoryMarker.undone", { title })}</span>;
    if (!current) return <span role="status">{t("memoryMarker.removed", { title })}</span>;
    if (current.revision > 1) return <>
      <span className="memory-marker-title" title={title}>{t("memoryMarker.changed", { title })}</span>
      <Button variant="link" size="sm" onClick={() => ctx.open(memory.id)}>{t("memoryMarker.open")}</Button>
    </>;
    return <>
      <span className="memory-marker-title" title={title}>{entries.length === 1 ? t("memoryMarker.saved", { title }) : title}</span>{scope}
      <Button variant="link" size="sm" busy={state === "undoing"} aria-label={t("memoryMarker.undo_aria", { title })} onClick={() => void undo(memory)}>{state === "failed" ? t("memoryMarker.retry") : t("memoryMarker.undo")}</Button>
      <Button variant="link" size="sm" aria-label={t("memoryMarker.open_aria", { title })} onClick={() => ctx.open(memory.id)}>{t("memoryMarker.open")}</Button>
      {state === "failed" && <span role="alert" className="memory-marker-error">{t("memoryMarker.undo_failed")}</span>}
    </>;
  };
  if (entries.length === 1) return <div className="memory-marker"><TofiIcon name="memory" size={14} />{row(entries[0])}</div>;
  return <div className="memory-marker is-many"><TofiIcon name="memory" size={14} /><Disclosure title={t("memoryMarker.many", { count: entries.length })}>
    <ul className="memory-marker-list">{entries.map(memory => <li key={memory.id} className="memory-marker-row">{row(memory)}</li>)}</ul>
  </Disclosure></div>;
}
