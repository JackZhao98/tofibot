import type { RefObject } from "react";
import { TakeoverBanner } from "../HandoverCards";
import { pendingTakeover, type Question } from "../questionTimeline";
import { useCardInView } from "./useCardInView";

/** The pinned takeover call-out, only while its card is scrolled out of view (the card itself is the ask when it is on screen). */
export default function TakeoverSlot({ items, archived, scrollRef, botName, onChanged }: { items: Question[]; archived?: boolean; scrollRef: RefObject<HTMLElement | null>; botName: (id: string) => string; onChanged: (resolved?: Question) => Promise<void> }) {
  const open = pendingTakeover(items, archived);
  const cardInView = useCardInView(open?.question_id, scrollRef);
  if (!open || cardInView) return null;
  return <div className="takeover-banner-slot"><TakeoverBanner key={open.question_id} item={open} botName={botName(open.bot_id)} onChanged={onChanged} /></div>;
}
