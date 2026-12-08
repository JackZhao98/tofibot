import type { Conversation } from "./types";

/**
 * Sidebar ordering.
 *
 * Pinned conversations sit in the tile dock in pin_order, the person's own order. The rest is the person's order too, once
 * they have dragged a row (sort_order, stamped placed_at): a row with activity newer than its placement goes back on top, by
 * recency, as in every chat app (owner 2026-12-07). Rows never placed by hand follow recency alone.
 */
const recency = (conversation: Conversation) => +new Date(conversation.last_message?.created_at ?? conversation.updated_at);

export function pinnedOf(list: Conversation[]): Conversation[] {
  return list.filter(conversation => conversation.pinned).sort((a, b) => (a.pin_order ?? 0) - (b.pin_order ?? 0) || a.id.localeCompare(b.id));
}

export function listOrder(list: Conversation[]): Conversation[] {
  const rest = list.filter(conversation => !conversation.pinned);
  const lifted = (c: Conversation) => recency(c) > (c.placed_at ?? 0);
  return rest.sort((a, b) => {
    const la = lifted(a), lb = lifted(b);
    if (la !== lb) return la ? -1 : 1;
    if (la) return recency(b) - recency(a) || a.id.localeCompare(b.id);
    return (a.sort_order || Infinity) - (b.sort_order || Infinity) || recency(b) - recency(a) || a.id.localeCompare(b.id);
  });
}

/** `placed`: the rows of the section the person placed by hand; the server stamps their placed_at. */
export type SidebarIds = { pinned: string[]; order: string[]; placed?: string[] };

/** Where `moved` lands when it leaves slot `from` for slot `to` (indexes into the array without it, `to` = final index). */
export function moveItem<T>(items: readonly T[], from: number, to: number): T[] {
  const next = [...items];
  const [item] = next.splice(from, 1);
  next.splice(Math.max(0, Math.min(next.length, to)), 0, item);
  return next;
}

/** Put `next` (a reordering of `slotIds`) back into the slots `slotIds` occupy inside `full`; other entries keep their place. */
export function fillSlots(full: readonly string[], slotIds: readonly string[], next: readonly string[]): string[] {
  const slots = new Set(slotIds);
  let cursor = 0;
  return full.map(id => (slots.has(id) ? next[cursor++] ?? id : id));
}

/** The optimistic local copy of a layout the server will store: renumbers pins and the manual order. */
export function applyLayout(list: Conversation[], layout: SidebarIds): Conversation[] {
  const pin = new Map(layout.pinned.map((id, index) => [id, index + 1]));
  const place = new Map(layout.order.map((id, index) => [id, index + 1]));
  // A stand-in until the server's stamp arrives with the next listing (keepLocalLayout keeps it only while the save is in flight).
  const stamp = Date.now();
  const placed = new Set(layout.placed ?? []);
  return list.map(conversation => {
    if (placed.has(conversation.id) && place.has(conversation.id)) return { ...conversation, pinned: false, pin_order: 0, sort_order: place.get(conversation.id)!, placed_at: stamp };
    const pinOrder = pin.get(conversation.id) ?? 0;
    const sortOrder = place.get(conversation.id) ?? conversation.sort_order ?? 0;
    if ((conversation.pin_order ?? 0) === pinOrder && Boolean(conversation.pinned) === pinOrder > 0 && (conversation.sort_order ?? 0) === sortOrder) return conversation;
    return { ...conversation, pinned: pinOrder > 0, pin_order: pinOrder, sort_order: sortOrder };
  });
}

/** Layout fields a refresh must not overwrite while a save is still in flight. */
export function keepLocalLayout(fresh: Conversation[], local: Conversation[]): Conversation[] {
  const byId = new Map(local.map(conversation => [conversation.id, conversation]));
  return fresh.map(conversation => {
    const mine = byId.get(conversation.id);
    return mine ? { ...conversation, pinned: mine.pinned, pin_order: mine.pin_order, sort_order: mine.sort_order, placed_at: mine.placed_at } : conversation;
  });
}
