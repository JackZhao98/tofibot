import { useCallback, useEffect, useRef, useState } from "react";
import { conversationAfterBotDeletion, conversationPath, readConversationRoute, resolveConversationRoute } from "./conversationRoute";
import { desktopState } from "./desktop";
import { linkRuntime } from "./settings/deepLinks";
import type { Bot, Conversation } from "./types";

export function useConversationNavigation(bots: Bot[], conversations: Conversation[], ready: boolean) {
  const [route, setRoute] = useState(() => readConversationRoute(window.location.pathname, window.location.hash, window.location.search));
  const [historyVersion, setHistoryVersion] = useState(0);
  const nativeFallback = useRef(desktopState().activeConversation);
  const recentlyViewed = useRef<string[]>([]);
  const index = useRef({ bots, conversations });
  index.current = { bots, conversations };
  const active = !ready ? undefined : route.kind === "home"
    ? conversations.find(conversation => conversation.id === nativeFallback.current && conversation.user_visible !== false)
      ?? conversations.find(conversation => !conversation.archived && conversation.user_visible !== false)
    : resolveConversationRoute(route, bots, conversations);

  const viewedID = active?.id;
  useEffect(() => {
    if (viewedID) recentlyViewed.current = [viewedID, ...recentlyViewed.current.filter(id => id !== viewedID)];
  }, [viewedID]);

  // An account with no Bot and no conversation has nothing a link could point at and nothing to "pick from the list": whatever
  // address the tab holds (a Bot of a previous install, a deleted one, a typo) lands on the first-run page, not on an error.
  const firstRun = ready && bots.length === 0 && conversations.length === 0;

  const writePath = useCallback((path: string, replace = false) => {
    if (window.location.pathname !== path) {
      window.history[replace ? "replaceState" : "pushState"](window.history.state, "", path + window.location.search + window.location.hash);
    }
    setRoute(readConversationRoute(path));
  }, []);

  // Canonicalize the initial default selection without adding a history entry.
  // Explicit targets are never replaced by refreshes or native saved selection.
  useEffect(() => {
    if (route.kind !== "home" || route.settings || !active) return;
    const path = conversationPath(active, bots);
    if (path) writePath(path, true);
  }, [route, active, bots, writePath]);

  useEffect(() => {
    if (!firstRun || route.kind === "home") return;
    window.history.replaceState(window.history.state, "", "/" + window.location.search);
    setRoute({ kind: "home" });
  }, [firstRun, route]);

  // An address that is a link into the settings (`/settings/models#defaults`, `/b/<id>/settings#model`): once the index is loaded the
  // matching cover opens and the address goes back to the conversation, because covers stay out of the address. A Bot or group that
  // is not in the signed-in account's index opens nothing and the route reads as unavailable.
  useEffect(() => {
    const address = route.kind === "unavailable" ? undefined : route.settings;
    if (!ready || !address || (route.kind !== "home" && !active)) return;
    const path = (active && conversationPath(active, index.current.bots)) || "/";
    window.history.replaceState(window.history.state, "", path);
    setRoute(readConversationRoute(path));
    void linkRuntime().then(module => module.openAddress(address));
  }, [route, ready, active]);

  useEffect(() => {
    const navigated = () => {
      setRoute(readConversationRoute(window.location.pathname, window.location.hash, window.location.search));
      setHistoryVersion(version => version + 1);
    };
    window.addEventListener("popstate", navigated);
    return () => window.removeEventListener("popstate", navigated);
  }, []);

  const selectConversation = useCallback((id: string, created?: Conversation) => {
    const conversation = created ?? index.current.conversations.find(item => item.id === id);
    if (!conversation) return;
    const path = conversationPath(conversation, index.current.bots);
    if (path) writePath(path);
  }, [writePath]);

  const returnAfterBotDeletion = useCallback((botID: string, conversationID: string) => {
    // An index refresh may already have removed the Bot while DELETE was in flight.
    // Only replace the deleted address if the person is still looking at it.
    const current = readConversationRoute(window.location.pathname);
    if (current.kind !== "bot" || current.id !== botID) return;
    const fallback = conversationAfterBotDeletion(conversationID, recentlyViewed.current, index.current.bots, index.current.conversations);
    const path = fallback && conversationPath(fallback, index.current.bots);
    writePath(path ?? "/", true);
  }, [writePath]);

  return { activeId: active?.id ?? null, selectConversation, returnAfterBotDeletion, historyVersion, routeUnavailable: ready && !firstRun && route.kind !== "home" && !active };
}
