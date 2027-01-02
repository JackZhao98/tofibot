// The header's two menus, in a chunk of their own: they are drawn only when open, and Workspace loads this after first paint
// (the way the sidebar menus load), so the entry carries none of their markup.
import { OverlayMenu } from "../overlays/OverlayHost";
import type { TFunction } from "i18next";
import type { RefObject } from "react";
import type { Conversation, Run, ToolActivity } from "../types";

export interface ComputerEntry {
  key: string;
  label: string;
  icon: "monitor" | "globe";
  pressed: boolean;
  on?: boolean;
  /** A Bot is working on this surface now (the header dot). */
  driven?: boolean;
  /** The person holds this surface (Mac browser handed over); shown, not driven. */
  human?: boolean;
  /** Which surface this is; the header names the working one, Mac first. */
  surface?: "bot_computer" | "mac_browser" | "mac_desktop";
  /** A status with no panel to open (Mac desktop work): listed, not clickable. */
  disabled?: boolean;
  /** data-* hooks of this source's toggle (scripts and the computer state read them). */
  attrs: Record<string, string>;
  toggle: () => void;
}

export interface MoreMenuProps {
  t: TFunction<readonly ["chat", "common"], undefined>;
  active: Conversation;
  trigger: RefObject<HTMLButtonElement | null>;
  setOpen: (open: boolean) => void;
  columnMode: boolean;
  hasComputer: boolean;
  tasks: () => void;
  members: () => void;
  terminal: () => void;
  memory: () => void;
  usage: () => void;
  copyLink: () => void;
  settings: () => void;
  remove: () => void;
}

export function MoreMenu({ t, active, trigger, setOpen, hasComputer, tasks, members, terminal, memory, usage, copyLink, settings, remove }: MoreMenuProps) {
  const pick = (action: () => void) => () => { trigger.current?.focus(); setOpen(false); action(); };
  const group = active.kind === "group";
  return <OverlayMenu open onOpenChange={setOpen} id="conversation-more-menu" className="more-menu" label={t("header.more")} trigger={trigger} align="end" sideOffset={6}>
    <button onClick={pick(tasks)}>{t("header.tasks")}</button>
    {group && <button onClick={pick(members)}>{t("header.open_members")}</button>}
    {hasComputer && <button onClick={pick(terminal)}>{t("header.terminal")}</button>}
    <button onClick={pick(memory)}>{group ? t("header.group_memory") : t("header.bot_memory")}</button>
    <button onClick={pick(usage)}>{t("header.usage")}</button>
    <button onClick={pick(copyLink)}>{t("header.copy_link")}</button>
    <button data-action="share" onClick={pick(() => void sharePublicly(active))}>{t("header.share_public")}</button>
    <button onClick={() => { trigger.current?.focus(); settings(); setOpen(false); }}>{group ? t("header.group_settings") : t("header.bot_settings")}</button>
    <button className="delete-menu-action" onClick={pick(remove)}>{group ? t("header.delete_group") : t("header.delete_bot")}</button>
  </OverlayMenu>;
}

export function SourceMenu({ entries, label, trigger, setOpen }: { entries: ComputerEntry[]; label: string; trigger: RefObject<HTMLButtonElement | null>; setOpen: (open: boolean) => void }) {
  return <OverlayMenu open onOpenChange={setOpen} id="computer-source-menu" className="more-menu source-menu" label={label} trigger={trigger} align="end" sideOffset={6}>
    {entries.map(entry => <button key={entry.key} {...entry.attrs} disabled={entry.disabled} onClick={() => { trigger.current?.focus(); setOpen(false); entry.toggle(); }}>{entry.label}</button>)}
  </OverlayMenu>;
}

export { botCatState } from "./botCatState";
export { CatTravel, catTravelOut } from "../catMotion";
export { WorkingCat, workingClip } from "./WorkingCat";

/** Public share link (contracts/share-links.md): freeze the conversation's text, copy the link, and open the page so
 * the person sees exactly what others will see. Revoked in Settings > Chats > Shared links. */
async function sharePublicly(active: Conversation) {
  const tab = window.open("about:blank", "_blank");
  try {
    // Plain fetch: importing api.ts from this lazy chunk would reshuffle the entry bundle (AGENTS.md).
    const response = await fetch(`/api/conversations/${encodeURIComponent(active.id)}/shares`, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" } });
    if (!response.ok) throw new Error(String(response.status));
    const row = await response.json() as { path: string };
    const url = new URL(row.path, window.location.origin).href;
    void navigator.clipboard?.writeText(url).catch(() => undefined);
    if (tab) { tab.opener = null; tab.location.href = url; }
  } catch {
    tab?.close();
  }
}
