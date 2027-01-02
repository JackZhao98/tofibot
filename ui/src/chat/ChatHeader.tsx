import { useEffect, useRef, useState } from "react";
import { arrowOpens, pressToggle } from "../overlays/OverlayHost";
import { BotAvatar } from "../ds/BotAvatar/BotAvatar";
import { ChatHeader as KitChatHeader, type ChatHeaderPosition } from "../ds/ChatHeader/ChatHeader";
import { IconButton } from "../ds/IconButton/IconButton";
import type { Bot, Conversation, Run, ToolActivity } from "../types";
import { type CoverId, type SidebarId, type WidgetId } from "../surfaces";
import type { TFunction } from "i18next";
import type { ComputerEntry } from "./HeaderMenus";
import type { Dispatch, RefObject, SetStateAction } from "react";

type HeaderMenus = typeof import("./HeaderMenus");

export interface ChatHeaderProps {
  chatHeaderRef: RefObject<HTMLElement | null>;
  setMobileList: Dispatch<SetStateAction<boolean>>;
  t: TFunction<readonly ["chat", "common"], undefined>;
  active: Conversation;
  columnMode: boolean;
  /** At the start of the conversation (the mark at the top of the list is in view). */
  atTop: boolean;
  /** A cover is open: the cat steps aside. */
  covered: boolean;
  /** The Bot card is open in the widget column: the cat is there, and the header shows none. */
  botCardOpen: boolean;
  /** Tapping a Bot's cat (wide layout): the cat travels to the top of the widget column and the Bot card opens. */
  openBotCard: () => void;
  toggleWidgetId: (id: WidgetId) => void;
  openCoverPanel: (id: CoverId) => void;
  botById: Map<string, Bot>;
  /** What the cat shows is worked out in the menus chunk (`botCatState`) from these. */
  cats: { runs: Run[]; activities: ToolActivity[]; asked: ReadonlySet<string>; asleep: (botId: string) => boolean };
  /** The 电脑 slot: the Bot computer, the Mac app's browser panel, the Macs this Bot can look at. One shows as a button; more open a menu. */
  computers: ComputerEntry[];
  artifactsOn: boolean;
  setArtifactsMode: Dispatch<SetStateAction<"artifacts" | "artifacts-bot" | "artifacts-group">>;
  toggleSidebarId: (id: SidebarId) => void;
  headerMenuTriggerRef: RefObject<HTMLButtonElement | null>;
  headerMenuOpen: boolean;
  setHeaderMenuOpen: Dispatch<SetStateAction<boolean>>;
  desktopBot: Bot | undefined;
  openTerminalSurface: () => void;
  openSidebarId: (id: SidebarId) => void;
  openWidgetId: (id: WidgetId) => void;
  openUsageSettings: () => void;
  copyConversationLink: (conversation: Conversation) => Promise<void>;
  confirmDelete: (conversation: Conversation) => void;
}

export function ChatHeader({ chatHeaderRef, setMobileList, t, active, columnMode, atTop, covered, botCardOpen, openBotCard, toggleWidgetId, openCoverPanel, botById, cats, computers, artifactsOn, setArtifactsMode, toggleSidebarId, headerMenuTriggerRef, headerMenuOpen, setHeaderMenuOpen, desktopBot, openTerminalSurface, openSidebarId, openWidgetId, openUsageSettings, copyConversationLink, confirmDelete }: ChatHeaderProps) {
  const [menus, setMenus] = useState<HeaderMenus | null>(null);
  useEffect(() => { void import("./HeaderMenus").then(setMenus); }, []);
  const [sourcesOpen, setSourcesOpen] = useState(false);
  const sourcesRef = useRef<HTMLButtonElement | null>(null);
  const ids = active.kind === "group" ? active.bot_ids : [active.bot_id ?? active.id];
  const bare = active.kind === "dm";
  const position: ChatHeaderPosition = bare ? "scrolled" : covered ? "aside" : atTop ? "top" : "scrolled";
  const any = (key: "pressed" | "on" | "driven") => computers.some(entry => entry[key]);
  const only = computers.length === 1 ? computers[0] : undefined;
  // The aggregate names the surface being worked on, the person's Mac first:
  // closing the panel must not hide that a Bot is on their machine. A surface
  // the person holds (human) is named when nothing is being driven.
  const surfaceRank = { mac_desktop: 0, mac_browser: 1, bot_computer: 2 } as const;
  const bySurface = (a: ComputerEntry, b: ComputerEntry) => (a.surface ? surfaceRank[a.surface] : 3) - (b.surface ? surfaceRank[b.surface] : 3);
  const activeEntry = computers.filter(entry => entry.driven).sort(bySurface)[0] ?? computers.filter(entry => entry.human).sort(bySurface)[0];
  const artifacts = <IconButton icon="folder" label={t("header.open_artifacts")} filled={artifactsOn} aria-pressed={artifactsOn} onClick={() => { if (columnMode) toggleWidgetId("artifacts"); else { setArtifactsMode("artifacts-group"); openCoverPanel("artifacts"); } }} />;
  const actions = <>
    {computers.length > 0 && <IconButton ref={sourcesRef} icon={only?.icon ?? activeEntry?.icon ?? "monitor"} animated={!only || only.icon === "monitor"} filled={any("pressed")} label={only?.label ?? activeEntry?.label ?? t("header.shared_computer")}
      className={`computer-button${any("on") ? " is-on" : ""}${any("driven") ? " is-driven" : ""}`}
      data-computer-surface={activeEntry?.surface}
      {...(only ? { ...only.attrs, "aria-pressed": only.pressed, disabled: only.disabled, onClick: only.toggle } : { "aria-haspopup": "menu", "aria-expanded": sourcesOpen, "aria-controls": sourcesOpen ? "computer-source-menu" : undefined, ...pressToggle(() => setSourcesOpen(open => !open)), onKeyDown: arrowOpens(setSourcesOpen) })}>{any("driven") && <span className="computer-driven-dot tb-chathead-driven" aria-hidden="true" />}</IconButton>}
    {sourcesOpen && !only && menus && <menus.SourceMenu entries={computers} label={t("header.shared_computer")} trigger={sourcesRef} setOpen={setSourcesOpen} />}
    {artifacts}
    <div className="header-more">
      <IconButton ref={headerMenuTriggerRef} icon="more" label={t("header.more")} aria-haspopup="menu" aria-expanded={headerMenuOpen} aria-controls={headerMenuOpen ? "conversation-more-menu" : undefined} {...pressToggle(() => setHeaderMenuOpen(open => !open))} onKeyDown={arrowOpens(setHeaderMenuOpen)} />
      {headerMenuOpen && menus && <menus.MoreMenu t={t} active={active} trigger={headerMenuTriggerRef} setOpen={setHeaderMenuOpen} columnMode={columnMode} hasComputer={!!desktopBot}
        tasks={() => toggleSidebarId("tasks")} members={() => openCoverPanel("group-settings")} terminal={openTerminalSurface}
        memory={() => openSidebarId("memory")} usage={openUsageSettings}
        copyLink={() => void copyConversationLink(active)} settings={() => openCoverPanel(active.kind === "dm" ? "bot-settings" : "group-settings")} remove={() => confirmDelete(active)} />}
    </div>
  </>;
  // A Bot's header is one big cat. The cat is the one element that travels: it carries the shared layout id, and it is simply not here while
  // the Bot card has it in the widget column (the card's cat takes over from this one's last box, and back).
  const away = bare && columnMode && botCardOpen;
  const catFor = (id: string) => {
    const name = botById.get(id)?.name ?? active.name;
    const state = menus?.botCatState(id, active.id, cats.runs, cats.activities, cats.asleep(id), cats.asked);
    const still = <BotAvatar key={id} id={id} name={name} coat="paper" size="var(--cat)" state={state} />;
    // A Bot's own chat shows its cat at work while a step runs; groups keep the still faces (the title needs the room).
    if (!bare || state !== "working" || !menus) return still;
    const step = cats.activities.filter(activity => activity.bot_id === id && activity.conversation_id === active.id && (activity.status === "running" || activity.status === "queued"))
      .reduce<typeof cats.activities[number] | undefined>((latest, activity) => !latest || activity.started_at >= latest.started_at ? activity : latest, undefined);
    return <menus.WorkingCat key={id} id={id} clip={step ? menus.workingClip(step) : "type"} name={name} fallback={still} />;
  };
  const faces = bare ? (away ? [] : [menus ? <menus.CatTravel key="cat" id={active.id} transition={menus.catTravelOut()} className="tb-chathead-travel">{catFor(ids[0])}</menus.CatTravel> : <span key="cat" className="tb-chathead-travel">{catFor(ids[0])}</span>]) : ids.map(catFor);
  return <KitChatHeader
    bare={bare}
    away={away}
    headerRef={chatHeaderRef}
    className="chat-header"
    position={position}
    title={active.name}
    subtitle={active.kind === "group" ? t("header.member_count", { count: active.bot_ids.length }) : undefined}
    avatars={faces}
    onOpen={() => active.kind === "group" ? openCoverPanel("group-settings") : columnMode ? openBotCard() : openCoverPanel("bot-settings")}
    openLabel={active.kind === "group" ? t("header.open_members") : botById.get(ids[0])?.name ?? active.name}
    menu={<IconButton icon="arrow-left" label={t("route.back_to_list")} className="back-button" onClick={() => setMobileList(true)} />}
    menuMode="narrow"
    drag={<span className="chat-header-drag" aria-hidden="true" />}
    actions={actions}
  />;
}
