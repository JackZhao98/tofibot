import { useCallback, useEffect, useRef, useState } from "react";
import { request } from "./api";
import { autoOpenWidget, closeWidget, setWidgetFolded, spaceFoldTarget, suppressedRunsOf, type Surfaces, type WidgetId, type WidgetsByConversation } from "./surfaces";
import { isTerminalRun } from "./runFamily";
import type { Message, Run } from "./types";

type Switches = { artifacts: boolean; computer: boolean };
/** TOFI is in front: the page is visible and its window has focus (the client's window, or the browser tab). */
const frontmost = () => document.visibilityState === "visible" && (typeof document.hasFocus !== "function" || document.hasFocus());
const media = (query: string) => typeof matchMedia === "function" ? matchMedia(query) : null;

/** Settings › Automatic behavior: whether the Artifacts and the Computer widget open by themselves. Wait for the computer preference before requesting pictures. */
function useSwitches() {
  const [value, setValue] = useState<Switches>({ artifacts: true, computer: false });
  useEffect(() => {
    const abort = new AbortController();
    const load = () => request<{ items: { key: string; value: unknown }[] }>("/api/automation-settings", { signal: abort.signal }).then(body => {
      const on = (key: string) => body.items?.find(item => item.key === key)?.value !== false;
      setValue({ artifacts: on("widget_artifacts_auto"), computer: on("widget_computer_auto") });
    }, () => undefined);
    void load();
    window.addEventListener("tofi:automation-changed", load);
    return () => { abort.abort(); window.removeEventListener("tofi:automation-changed", load); };
  }, []);
  return value;
}

/**
 * The automatic life of the widgets (docs/design/widgets-and-sidebar.md sections 2.1, 3, 6): the Artifacts widget opens when the first
 * file a Bot made arrives in this conversation; the Computer widget opens when a Bot takes the desktop here, folds when the run ends
 * (or 30 s after losing the lease), and stays closed for a run the person closed it in; with three or more widgets open on a short window the ones at the bottom of the
 * fixed order fold (never the computer), except the ones the person unfolded. Nothing here moves focus or closes a cover.
 */
export function useWidgetAutomation({ activeId, ready, messages, runs, columnMode, hasComputer, externalComputer = false, surfaces, setSurfaces, botRunId, browserLive, holderKind, bigComputer, phoneSheet, memory }: {
  activeId?: string; ready: boolean; messages: readonly Message[]; runs: readonly Run[]; columnMode: boolean; hasComputer: boolean; externalComputer?: boolean; surfaces: Surfaces;
  setSurfaces: (update: (current: Surfaces) => Surfaces) => void;
  /** The run of the Bot using the selected source in this conversation. */
  botRunId?: string;
  browserLive?: boolean;
  /** Who holds the desktop now, in any conversation. */
  holderKind?: string;
  bigComputer: boolean;
  /** A narrow screen shows the big window as a full-screen sheet and has no small one: nothing opens there by itself. */
  phoneSheet: boolean;
  /** What each conversation remembers of its widgets (surfaces.ts); the runs the person closed the computer in are kept there. */
  memory: { readonly current: WidgetsByConversation };
}) {
  const switches = useSwitches();
  const [short, setShort] = useState(() => media("(max-height: 759.98px)")?.matches ?? false);
  useEffect(() => {
    const list = media("(max-height: 759.98px)");
    if (!list) return;
    const sync = () => setShort(list.matches);
    list.addEventListener("change", sync);
    return () => list.removeEventListener("change", sync);
  }, []);

  // Artifacts: a Bot's file that arrives after the conversation was loaded (older pages and the first load are not arrivals).
  const seen = useRef(new Map<string, { maxSeq: number; ids: Set<string> }>());
  const filed = useRef(new Set<string>());
  useEffect(() => {
    if (!activeId || !ready) return;
    const mine = messages.filter(message => message.conversation_id === activeId && !message.local);
    const files = mine.filter(message => message.role === "assistant" && message.attachments?.length);
    const maxSeq = mine.reduce((top, message) => Math.max(top, message.seq), 0);
    const record = seen.current.get(activeId);
    if (!record) { seen.current.set(activeId, { maxSeq, ids: new Set(files.map(message => message.id)) }); return; }
    const arrived = files.filter(message => message.seq > record.maxSeq && !record.ids.has(message.id));
    record.maxSeq = Math.max(record.maxSeq, maxSeq);
    for (const message of arrived) record.ids.add(message.id);
    if (arrived.length && columnMode && switches.artifacts && !filed.current.has(activeId)) {
      filed.current.add(activeId);
      setSurfaces(state => autoOpenWidget(state, "artifacts"));
    }
  }, [activeId, ready, messages, columnMode, setSurfaces, switches]);

  // Computer: a Bot takes the desktop in this conversation. `autoOpened`: this window came up by itself, so it also leaves by itself.
  const autoOpened = useRef(false);
  const lastRun = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!botRunId) { lastRun.current = undefined; return; }
    if (lastRun.current === botRunId) return;
    if (!hasComputer || !switches.computer || !activeId || suppressedRunsOf(memory.current, activeId).has(botRunId)) return;
    // Every layout, but only while TOFI is in front and this is the conversation being looked at (this hook is scoped to it); a Bot at work
    // in the background only lights the computer button. Never on a phone, where opening means a full-screen sheet.
    if (!columnMode && phoneSheet || !frontmost()) return;
    lastRun.current = botRunId;
    // A folded strip opens again for a new run: the person should see the Bot at work.
    setSurfaces(state => {
      if (state.widgets.includes("computer")) return setWidgetFolded(state, "computer", false);
      autoOpened.current = true;
      return autoOpenWidget(state, "computer");
    });
  }, [botRunId, columnMode, phoneSheet, hasComputer, setSurfaces, switches, activeId, memory]);

  // A missing lease can be a brief gap between actions. A confirmed end
  // needs no grace period. Remember the run even if its lease went away first.
  const botRan = useRef<string | undefined>(undefined);
  const computerOpen = surfaces.widgets.includes("computer");
  const computerFolded = surfaces.folded.includes("computer");
  if (!computerOpen) { botRan.current = undefined; autoOpened.current = false; }
  else if (botRunId) botRan.current = botRunId;
  const ended = !externalComputer && !botRunId && !!botRan.current &&
    runs.some(run => run.id === botRan.current && run.conversation_id === activeId && isTerminalRun(run));
  useEffect(() => {
    // Returning to a narrow phone layout must not turn an automatic preview
    // into a full-screen interactive session. A manual window stays open.
    if (autoOpened.current && !externalComputer && holderKind !== "human" && (phoneSheet || (browserLive && !bigComputer))) {
      lastRun.current = undefined;
      autoOpened.current = false;
      setSurfaces(state => closeWidget(state, "computer"));
      return;
    }
    if (externalComputer && !autoOpened.current) return;
    if (!computerOpen || computerFolded || !botRan.current || botRunId || holderKind === "human" || bigComputer) return;
    // In the column the card folds into its strip. A floating mini window that the Bot opened closes (the person's own never does).
    const fold = () => {
      botRan.current = undefined;
      if (columnMode && !externalComputer) setSurfaces(state => setWidgetFolded(state, "computer", true));
      else if (autoOpened.current) { autoOpened.current = false; setSurfaces(state => closeWidget(state, "computer")); }
    };
    if (ended) { fold(); return; }
    const timer = window.setTimeout(fold, 30_000);
    return () => window.clearTimeout(timer);
  }, [activeId, computerOpen, computerFolded, botRunId, ended, browserLive, holderKind, bigComputer, columnMode, externalComputer, phoneSheet, setSurfaces]);

  // Space: three or more widgets on a short window. The bottom one of the fixed order folds first (Artifacts,
  // then the Terminal); the next follows only if the column still overflows. The computer never folds this way.
  const unfolded = useRef(new Map<string, Set<WidgetId>>());
  const latest = useRef(surfaces);
  latest.current = surfaces;
  useEffect(() => {
    if (!columnMode || !short || !activeId || surfaces.widgets.length < 3) return;
    const timer = window.setTimeout(() => {
      const column = document.querySelector<HTMLElement>(".widget-column");
      const overflow = Boolean(column && column.scrollHeight > column.clientHeight + 1);
      const next = spaceFoldTarget(latest.current, { skip: unfolded.current.get(activeId), overflow });
      if (next) setSurfaces(state => state.widgets.length < 3 ? state : setWidgetFolded(state, next, true));
    }, 300);
    return () => window.clearTimeout(timer);
  }, [columnMode, short, activeId, surfaces.widgets, surfaces.folded, setSurfaces]);

  const noteClose = useCallback((id: WidgetId) => {
    if (id === "computer" && lastRun.current && activeId) suppressedRunsOf(memory.current, activeId).add(lastRun.current);
    if (id === "artifacts" && activeId) filed.current.add(activeId);
  }, [activeId, memory]);
  const noteUnfold = useCallback((id: WidgetId) => {
    if (!activeId) return;
    const set = unfolded.current.get(activeId) ?? new Set<WidgetId>();
    set.add(id);
    unfolded.current.set(activeId, set);
  }, [activeId]);
  return { noteClose, noteUnfold, computerAuto: switches.computer };
}
