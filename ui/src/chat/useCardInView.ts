import { useEffect, useState, type RefObject } from "react";

/**
 * Whether a question's card is on screen in the conversation's scroll area. A call-out that repeats the card (the pinned
 * takeover banner) shows only while the card itself is out of view, so the same ask never appears twice at once.
 * A card that is not rendered (older than the loaded history) counts as out of view.
 */
export function useCardInView(questionId: string | undefined, scrollRef: RefObject<HTMLElement | null>) {
  const [inView, setInView] = useState(false);
  useEffect(() => {
    const root = scrollRef.current;
    if (!questionId || !root) { setInView(false); return; }
    let observed: Element | null = null;
    const io = new IntersectionObserver(entries => { for (const entry of entries) setInView(entry.isIntersecting); }, { root, threshold: 0.25 });
    const attach = () => {
      const card = root.querySelector(`[data-question-id="${CSS.escape(questionId)}"]`);
      if (card === observed) return;
      if (observed) io.unobserve(observed);
      observed = card;
      if (card) io.observe(card); else setInView(false);
    };
    attach();
    // The card mounts, remounts or leaves as history loads and the timeline regroups.
    const mo = new MutationObserver(attach);
    mo.observe(root, { childList: true, subtree: true });
    return () => { io.disconnect(); mo.disconnect(); };
  }, [questionId, scrollRef]);
  return inView;
}
