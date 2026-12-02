import { useReducedMotion, motion } from "motion/react";
import { useId } from "react";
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
  const reduce = useReducedMotion();
  const headId = useId();
  const { facts, chips, needsYou, done } = resultParts(result);
  const showChips = interactive && chips.length > 0;
  if (!facts.length && !showChips) return null;
  const rise = (delay: number) => live && !reduce ? { initial: { opacity: 0, y: 6 }, animate: { opacity: 1, y: 0 }, transition: { duration: 0.18, ease: [0.2, 0.8, 0.2, 1] as const, delay } } : { initial: false as const };
  return <div className="result-tail" data-result-tail="">
    {facts.length > 0 && <motion.div {...rise(0)}>
      <Card variant={needsYou ? "raised" : "quiet"} className="result-card" role="group" aria-labelledby={needsYou || done ? headId : undefined} aria-label={needsYou || done ? undefined : t("result.facts_label")}>
        {(needsYou || done) && <header className="result-head" id={headId}><Badge tone={needsYou ? "needs" : "done"}>{t(needsYou ? "result.outcome.needs_you" : "result.outcome.done")}</Badge></header>}
        <dl className="result-facts" aria-label={t("result.facts_label")}>
          {facts.map(f => <div key={f.label}><dt className="tb-eyebrow">{f.label}</dt><dd>{f.value}</dd></div>)}
        </dl>
      </Card>
    </motion.div>}
    {showChips && <motion.div className="result-chips" role="group" aria-label={t("result.next_title")} {...rise(0.04)}>
      <h2 className="result-next-label">{t("result.next_title")}</h2>
      <div className="result-chips-row">
        {chips.map(chip => <Button key={chip} variant="secondary" className="result-chip" onClick={() => onPick(chip)}>{chip}</Button>)}
      </div>
    </motion.div>}
  </div>;
}
