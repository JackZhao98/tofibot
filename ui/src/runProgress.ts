import type { Message, Run } from "./types";

/** Mid-run assistant messages: "progress" (a <progress> note or legacy row, foldable) and "segment" (untagged answer, never folded). Neither is the run's final reply. */
export const isMidRunKind = (kind: Message["kind"]) => kind === "progress" || kind === "segment" || kind === "internal";

/** Fold only <progress> notes (kind "progress", which also covers legacy rows) of a successfully finished run with a visible final answer. Answers (kind "segment") always stay visible. */
export function foldCompletedProgress(messages: Message[], runs: Run[]) {
  const doneRuns = new Set(runs.filter(run => run.status === "done").map(run => run.id));
  const finalByRun = new Map<string, Message>();
  for (const message of messages) {
    if (message.role === "assistant" && message.run_id && doneRuns.has(message.run_id) && !message.kind) {
      finalByRun.set(message.run_id, message);
    }
  }
  const progressByFinalId = new Map<string, Message[]>();
  const visible = messages.filter(message => {
    // A structured run's private working text ("internal") is never a chat row, whatever the run's state; it is shown only under "View activity" (attached to the final answer when there is one).
    if (message.kind === "internal") {
      const final = message.run_id ? finalByRun.get(message.run_id) : undefined;
      if (final && final.seq > message.seq) {
        const notes = progressByFinalId.get(final.id) ?? [];
        notes.push(message);
        progressByFinalId.set(final.id, notes);
      }
      return false;
    }
    if (message.kind !== "progress" || !message.run_id) return true;
    const final = finalByRun.get(message.run_id);
    if (!final || final.seq <= message.seq) return true;
    const progress = progressByFinalId.get(final.id) ?? [];
    progress.push(message);
    progressByFinalId.set(final.id, progress);
    return false;
  });
  return { visible, progressByFinalId };
}

export type ProgressNote = { text: string; at: string };

/** One status-line sentence from a progress note: first line, first sentence, capped. */
export function progressStatusText(content: string): string {
  const line = content.replace(/[*_`#]/g, "").split("\n").map(part => part.trim()).find(Boolean) ?? "";
  const sentence = line.split(/(?<=[.!?\u3002\uff01\uff1f])\s+/)[0]?.trim() ?? "";
  return sentence.length > 90 ? `${sentence.slice(0, 90).trimEnd()}…` : sentence;
}

/** The newest progress note per run, for the working status line. */
export function latestProgressByRun(messages: Message[]): Record<string, ProgressNote> {
  const latest: Record<string, ProgressNote> = {};
  for (const message of [...messages].sort((a, b) => a.seq - b.seq)) {
    if (message.role !== "assistant" || message.kind !== "progress" || !message.run_id) continue;
    const text = progressStatusText(message.content);
    if (text) latest[message.run_id] = { text, at: message.created_at };
  }
  return latest;
}
