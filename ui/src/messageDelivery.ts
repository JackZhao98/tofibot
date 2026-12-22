import type { Conversation, Message, Run } from "./types";
import type { RunSignal } from "./chat/RunActivity";

export type DeliveryState = "queued" | "sending_now" | "read" | "dropped";

// Capture what the person is steering before uploading files or awaiting
// the network. The server still decides whether the run accepts input.
export function expectedSteerRun(conversation: Conversation, runs: readonly Run[]): string | undefined {
  if (conversation.kind !== "dm" || !conversation.bot_id) return;
  const targets = runs.filter(run => run.conversation_id === conversation.id && run.bot_id === conversation.bot_id
    && (run.status === "running" || run.status === "waiting")
    && run.kind !== "schedule" && run.kind !== "triage" && !run.finishing_reason && !run.stop_state);
  return targets.length === 1 ? targets[0].id : undefined;
}

// A boundary read supersedes the previous model request. Do not keep
// showing its retry countdown or thinking headline until the next delta.
export function clearReadRunSignal(signals: Record<string, RunSignal>, event: Record<string, unknown>) {
  const id = event.run_id;
  if (event.state !== "read" || typeof id !== "string" || !signals[id]) return signals;
  const next = { ...signals };
  delete next[id];
  return next;
}

/**
 * Applies an `inbox` stream event ({message_id, state}) to the message it names. A late "queued" never undoes a "read" or a
 * "dropped" (the stream can replay out of order after a reconnect). "withdrawn" removes the message: the person took it back
 * before the run read it. The server lists "queued" and "dropped" in history; "read" exists only in a session that saw it
 * happen, its note fades away by CSS (send-receipt.css).
 */
export const applyInbox = (messages: Message[], event: Record<string, unknown>): Message[] => {
  if (event.state === "withdrawn") return messages.some(message => message.id === event.message_id) ? messages.filter(message => message.id !== event.message_id) : messages;
  if (event.state !== "queued" && event.state !== "read" && event.state !== "dropped") return messages;
  return messages.map(message => {
    if (message.id !== event.message_id) return message;
    if (event.state === "queued" && (message.delivery === "read" || message.delivery === "dropped" || message.delivery === "sending_now")) return message;
    if (event.state === "dropped" && message.delivery === "read") return message;
    return { ...message, delivery: event.state as DeliveryState };
  });
};
