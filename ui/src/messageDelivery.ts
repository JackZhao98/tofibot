import type { Message } from "./types";

export type DeliveryState = "queued" | "sending_now" | "read" | "dropped";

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
