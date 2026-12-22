import { Hint } from "./ds/Hint/Hint";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { layerRoot, topLayerDialog } from "./layers";
import { applySkin, devSkin } from "./skin/skin";

export type ThemePreference = "system" | "light" | "dark";
export function useAppearance() {
  const [preference, setPreference] = useState<ThemePreference>(() => {
    try { const value = localStorage.getItem("tofi:appearance") ?? window.tofiDesktop?.themePreference; return value === "light" || value === "dark" ? value : "system"; } catch { return "system"; }
  });
  const [systemDark, setSystemDark] = useState(() => matchMedia("(prefers-color-scheme: dark)").matches);
  useEffect(() => {
    const media = matchMedia("(prefers-color-scheme: dark)");
    const change = () => setSystemDark(media.matches);
    media.addEventListener("change", change);
    const sync = (event: StorageEvent) => { if (event.key === "tofi:appearance") setPreference(event.newValue === "dark" || event.newValue === "light" ? event.newValue : "system"); };
    window.addEventListener("storage", sync);
    return () => { media.removeEventListener("change", change); window.removeEventListener("storage", sync); };
  }, []);
  const theme = preference === "system" ? (systemDark ? "dark" : "light") : preference;
  useLayoutEffect(() => {
    const syncPageColor = () => {
      const pageColor = getComputedStyle(document.documentElement).getPropertyValue("--bg").trim();
      // index.html ships a light/dark pair keyed on the OS setting; the in-app choice wins once it runs, so drop the media query.
      if (pageColor) document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]').forEach(meta => { meta.removeAttribute("media"); meta.setAttribute("content", pageColor); });
    };
    // A dev build may ask for a skin with ?skin=. devSkin() is null in a production build.
    applySkin(theme, devSkin() ?? undefined);
    syncPageColor();
  }, [theme]);
  useEffect(() => { void window.tofiDesktop?.appearance(preference); }, [preference]);
  function choose(value: ThemePreference) { setPreference(value); try { localStorage.setItem("tofi:appearance", value); window.dispatchEvent(new StorageEvent("storage", { key: "tofi:appearance", newValue: value })); } catch { /* Keep in-memory preference. */ } }
  return { preference, theme, choose };
}

/** Preserve the outgoing surface so closing has the same continuity as opening. */
export function useSurfacePresence<T>(value: T | null, duration = 220) {
  const [retained, setRetained] = useState<T | null>(value);
  useEffect(() => {
    if (value !== null) { setRetained(value); return; }
    const timer = window.setTimeout(() => setRetained(null), matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : duration);
    return () => clearTimeout(timer);
  }, [value, duration]);
  return value ?? retained;
}

/** Quiet, delayed tooltips for icon-only actions. No timers or listeners per row. */
export function ActionHints() {
  const hintNode = useRef<HTMLDivElement | null>(null);
  const [hint, setHint] = useState<{ text: string; tone?: string; anchor: DOMRectReadOnly; rail: boolean; host: HTMLElement } | null>(null);
  const target = useRef<HTMLElement | null>(null);
  useEffect(() => {
    let timer: number | undefined;
    let visible = false;
    // Where the element sat when it was chosen: a scroll that leaves it in place (a list settling by a pixel) keeps the hint.
    let anchor: { left: number; top: number } | null = null;
    // How far each ancestor was scrolled then. Position alone is not enough: a scroll can bring a different
    // element into the same spot (the hover actions follow the message under the pointer).
    let scrolledAt = new Map<Element, [number, number]>();
    let hiddenAt = -Infinity;
    // A hint whose text changes while it shows (a group's read-by names) follows the element.
    const watch = new MutationObserver(() => {
      const element = target.current;
      const text = element?.dataset.hint;
      if (!element?.isConnected || !text?.trim()) { hide(); return; }
      const box = element.getBoundingClientRect();
      setHint(current => current && { ...current, text, anchor: box });
    });
    // Moving from one icon to its neighbour keeps the explanation flowing: only the first hint pays the delay.
    const hide = () => { clearTimeout(timer); watch.disconnect(); if (visible) { visible = false; hiddenAt = performance.now(); } target.current = null; setHint(null); };
    const show = (event: Event) => {
      if (event instanceof PointerEvent && event.pointerType !== "mouse") return;
      const element = event.target instanceof Element ? event.target.closest<HTMLElement>("[data-hint]") : null;
      if (!element || element.closest("[inert]")) { hide(); return; }
      if (target.current === element) return;
      hide(); target.current = element;
      const box = element.getBoundingClientRect(); anchor = { left: box.left, top: box.top };
      scrolledAt = new Map();
      for (let node = element.parentElement; node; node = node.parentElement) scrolledAt.set(node, [node.scrollTop, node.scrollLeft]);
      timer = window.setTimeout(() => {
        if (!element.isConnected || !element.dataset.hint?.trim() || element.closest("[inert]")) { hide(); return; }
        visible = true;
        const rect = element.getBoundingClientRect();
        watch.observe(element, { attributeFilter: ["data-hint"] });
        const host = topLayerDialog() ?? layerRoot();
        const rail = Boolean(element.closest(".sidebar-collapsed") && matchMedia("(min-width:768px)").matches);
        setHint({ text: element.dataset.hint || "", tone: element.dataset.hintTone, anchor: rect, rail, host });
      }, event.type === "focusin" ? 150 : performance.now() - hiddenAt < 400 ? 0 : 500);
    };
    const scrolled = (event: Event) => {
      const element = target.current;
      const scroller = event.target === document ? document.scrollingElement : event.target;
      const before = scroller instanceof Element ? scrolledAt.get(scroller) : undefined;
      const scrolledAway = before !== undefined && (Math.abs((scroller as Element).scrollTop - before[0]) >= 4 || Math.abs((scroller as Element).scrollLeft - before[1]) >= 4);
      if (element && anchor && !scrolledAway) { const box = element.getBoundingClientRect(); if (Math.abs(box.left - anchor.left) < 4 && Math.abs(box.top - anchor.top) < 4) return; }
      hide();
    };
    const leave = (event: PointerEvent) => { if (!target.current?.contains(event.relatedTarget as Node | null)) hide(); };
    document.addEventListener("pointerover", show);
    document.addEventListener("pointerout", leave);
    document.addEventListener("focusin", show);
    document.addEventListener("focusout", hide);
    document.addEventListener("pointerdown", hide);
    document.addEventListener("keydown", hide);
    window.addEventListener("scroll", scrolled, true);
    window.addEventListener("resize", hide);
    return () => { hide(); document.removeEventListener("pointerover", show); document.removeEventListener("pointerout", leave); document.removeEventListener("focusin", show); document.removeEventListener("focusout", hide); document.removeEventListener("pointerdown", hide); document.removeEventListener("keydown", hide); window.removeEventListener("scroll", scrolled, true); window.removeEventListener("resize", hide); };
  }, []);
  useLayoutEffect(() => {
    const node = hintNode.current;
    if (!hint || !node) return;
    const a = hint.anchor, pad = 8;
    // Keep a long list of names clear of its trigger in short windows.
    const aboveRoom = a.top - pad * 2, belowRoom = innerHeight - a.bottom - pad * 2;
    node.style.maxHeight = `${Math.max(24, hint.rail ? innerHeight - pad * 2 : Math.max(aboveRoom, belowRoom))}px`;
    const box = node.getBoundingClientRect();
    let left: number, top: number;
    if (hint.rail) {
      left = a.right + 10;
      if (left + box.width > innerWidth - pad) left = a.left - box.width - 10;
      left = Math.max(pad, Math.min(innerWidth - pad - box.width, left));
      top = Math.max(pad, Math.min(innerHeight - pad - box.height, a.top + (a.height - box.height) / 2));
    } else {
      left = Math.max(pad, Math.min(innerWidth - pad - box.width, a.left + (a.width - box.width) / 2));
      const above = a.top - 8 - box.height >= pad;
      top = above ? a.top - 8 - box.height : a.bottom + 8;
      top = Math.max(pad, Math.min(innerHeight - pad - box.height, top));
    }
    node.style.left = `${left}px`;
    node.style.top = `${top}px`;
  }, [hint]);
  return hint ? createPortal(<Hint className="action-hint" tone={hint.tone === "quiet" ? "quiet" : undefined} ref={hintNode} style={{ left: 0, top: 0 }}>{hint.text}</Hint>, hint.host) : null;
}
