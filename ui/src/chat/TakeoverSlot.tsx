import { useLayoutEffect, type RefObject } from "react";
import { TakeoverBanner } from "../HandoverCards";
import type { Question } from "../questionTimeline";
import { useCardInView } from "./useCardInView";

/** Keep the dialog mounted while scrolling changes which call-out is visible. */
export default function TakeoverSlot({ item, prompt, scrollRef, botName, onChanged }: {
  item: Question; prompt: boolean; scrollRef: RefObject<HTMLElement | null>;
  botName: (id: string) => string; onChanged: (resolved?: Question) => Promise<void>;
}) {
  const cardInView = useCardInView(item.question_id, scrollRef);
  // The banner is outside the scroller. Non-overlay scrollbars take space
  // out of the list at every width, including phones without a widget column.
  useLayoutEffect(() => {
    const scroller = scrollRef.current;
    const pane = scroller?.closest<HTMLElement>(".chat-pane");
    if (!scroller || !pane) return;
    const measure = () => pane.style.setProperty("--takeover-scrollbar", `${scroller.offsetWidth - scroller.clientWidth}px`);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(scroller);
    return () => { observer.disconnect(); pane.style.removeProperty("--takeover-scrollbar"); };
  }, [scrollRef]);
  return <TakeoverBanner item={item} botName={botName(item.bot_id)} onChanged={onChanged} prompt={prompt} pinned={!cardInView} />;
}
