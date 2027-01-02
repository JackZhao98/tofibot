import { useEffect, useState } from "react";
import { api } from "./api";
import { Badge } from "./ds/Badge/Badge";
import { Banner } from "./ds/Banner/Banner";
import { Button } from "./ds/Button/Button";
import { Tag } from "./ds/Tag/Tag";
import { BotAvatar } from "./BotAvatar";
import { Disclosure } from "./InteractionPrimitives";
import { formatRelativeTime } from "./i18n/format";
import { useTranslation } from "./i18n";
import type { Bot, Commitment, Conversation } from "./types";

/**
 * Open commitments from the ledger (GET /api/commitments): cross-session
 * promises a Bot carries, shown in the work panel above goals and to-dos.
 * Read-only here — the Bot manages the ledger through its commitment tool.
 * The section hides itself when nothing is open, so the panel stays as it
 * was for Bots without commitments.
 */
export function CommitmentSection({ botId, memberIds, member, bots, conversations, refreshToken, onNavigate, onCount }: {
  /** Set in a Bot's own panel: narrows the ledger request to that Bot. */
  botId?: string;
  /** Group members whose commitments belong in this panel (group view). */
  memberIds?: string[];
  /** The panel's member filter, applied on top of memberIds. */
  member?: string;
  bots: Bot[];
  conversations: Conversation[];
  refreshToken: number;
  onNavigate: (id: string) => void;
  onCount?: (count: number) => void;
}) {
  const { t } = useTranslation("work");
  const [items, setItems] = useState<Commitment[]>([]);
  const [failed, setFailed] = useState(false);
  const memberKey = (memberIds ?? []).join(",");
  useEffect(() => {
    let live = true;
    api.commitments(botId)
      .then(rows => {
        if (!live) return;
        const ids = memberKey ? memberKey.split(",") : null;
        setItems(rows.filter(row => row.status === "open" && (!ids || ids.includes(row.bot_id))));
        setFailed(false);
      })
      .catch(() => { if (live) setFailed(true); });
    return () => { live = false; };
  }, [botId, memberKey, refreshToken]);
  const visible = items
    .filter(item => !member || item.bot_id === member)
    .sort((a, b) => {
      // Soonest follow-up first; commitments without one keep ledger order last.
      const at = a.next_followup_at ? Date.parse(a.next_followup_at) : Infinity;
      const bt = b.next_followup_at ? Date.parse(b.next_followup_at) : Infinity;
      return at - bt || Date.parse(a.created_at) - Date.parse(b.created_at);
    });
  useEffect(() => { onCount?.(visible.length); }, [visible.length, onCount]);
  if (failed) return <Banner tone="error" className="work-banner">{t("panel.commitments_load_failed")}</Banner>;
  if (!visible.length) return null;
  const now = Date.now();
  return <section className="work-section work-commitments"><h3>{t("panel.commitments")} <span>{visible.length}</span></h3>
    {visible.map(item => {
      const followup = item.next_followup_at ? Date.parse(item.next_followup_at) : NaN;
      const overdue = Number.isFinite(followup) && followup < now;
      const source = item.conversation_id ? conversations.find(value => value.id === item.conversation_id) : undefined;
      return <article className="work-row work-commitment" key={item.id}>
        <div className="work-row-main"><strong>{item.title}</strong>
          <div className="work-row-meta">
            {!botId && <Tag className="work-provenance"><BotAvatar id={item.bot_id} mini />{bots.find(bot => bot.id === item.bot_id)?.name || "Bot"}</Tag>}
            {Number.isFinite(followup) && <span className="work-commitment-followup">{t("panel.commitment_followup", { when: formatRelativeTime(item.next_followup_at!, now) })}</span>}
            {overdue && <Badge tone="error">{t("panel.commitment_overdue")}</Badge>}
            {source && <Button variant="ghost" size="sm" className="work-provenance" onClick={() => onNavigate(source.id)}>{source.name || t("panel.original_conversation")}</Button>}
          </div>
          {item.detail && <Disclosure title={t("panel.details")}><div className="work-item-details"><p>{item.detail}</p></div></Disclosure>}
        </div>
      </article>;
    })}
  </section>;
}
