import { useId, useLayoutEffect, useRef } from "react";
import { EASE, MOTION } from "../motion";
import { useTranslation } from "../i18n";
import { Badge } from "../ds/Badge/Badge";
import { Button } from "../ds/Button/Button";
import { Card } from "../ds/Card/Card";
import type { Message } from "../types";
import "./result-tail.css";

type Result = NonNullable<Message["result"]>;

const MAX = { facts: 3, chips: 3, label: 40, value: 120, chip: 160 };

/** The Bot's own words, bounded the way the server bounds them: trimmed, empties and repeats dropped. */
export function resultParts(result: Message["result"]): { facts: { label: string; value: string }[]; chips: string[]; needsYou: boolean; done: boolean } {
  const facts = (result?.facts ?? []).map(f => ({ label: f.label.trim().slice(0, MAX.label), value: f.value.trim().slice(0, MAX.value) })).filter(f => f.label && f.value).slice(0, MAX.facts);
  const seen = new Set<string>();
  const chips = (result?.follow_ups ?? []).map(c => c.trim().slice(0, MAX.chip)).filter(c => c && !seen.has(c.toLowerCase()) && seen.add(c.toLowerCase())).slice(0, MAX.chips);
  return { facts, chips, needsYou: result?.outcome === "blocked", done: result?.outcome === "done" };
}

/**
 * Under a finished run's answer: a receipt of the key facts the Bot named (a stamp for how it ended) and the follow-ups it proposed.
 * A chip only fills the composer; the person sends. Chips show on the conversation's latest message only, so a stale next step
 * never sits under older work. No facts and no follow-ups: nothing is drawn.
 */
export default function ResultTail({ result, live, interactive, onPick }: { result: Message["result"]; /** The message arrived while the person was here. */ live: boolean; /** The latest message of the conversation. */ interactive: boolean; onPick: (text: string) => void }) {
  const { t } = useTranslation("chat");
  const tail = useRef<HTMLDivElement>(null);
  const headId = useId();
  const { facts, chips, needsYou, done } = resultParts(result);
  const showChips = interactive && chips.length > 0;
  const shown = facts.length > 0 || showChips;
  // Entry only, when the answer arrives while the person is here: the card, then the chips, a short rise. Reduced motion draws the final state.
  useLayoutEffect(() => {
    if (!live || !shown || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    [...(tail.current?.children ?? [])].forEach((child, i) => child.animate({ opacity: [0, 1], transform: ["translateY(6px)", "translateY(0)"] }, { duration: MOTION.base, delay: i * MOTION.instant / 2, easing: EASE.settle, fill: "backwards" }));
  }, [live, shown]);
  if (!shown) return null;
  return <div className="result-tail" data-result-tail="" ref={tail}>
    {facts.length > 0 && <div>
      <Card variant={needsYou ? "raised" : "quiet"} className={`result-card${needsYou ? " is-needs-you" : ""}`} role="group" aria-labelledby={needsYou ? headId : undefined} aria-label={needsYou ? undefined : t(done ? "result.outcome.done" : "result.facts_label")}>
        {needsYou && <header className="result-head" id={headId}><Badge tone="needs">{t("result.outcome.needs_you")}</Badge></header>}
        <dl className="result-facts" data-count={facts.length} aria-label={t("result.facts_label")}>
          {facts.map(f => <div key={f.label} className="result-fact"><dt className="tb-eyebrow">{f.label}</dt><dd>{f.value}</dd></div>)}
        </dl>
      </Card>
    </div>}
    {showChips && <div className="result-chips" role="group" aria-label={t("result.next_title")}>
      <h2 className="result-next-label">{t("result.next_title")}</h2>
      <div className="result-chips-row">
        {chips.map(chip => <Button key={chip} variant="secondary" className="result-chip" onClick={() => onPick(chip)}>{chip}</Button>)}
      </div>
    </div>}
  </div>;
}
