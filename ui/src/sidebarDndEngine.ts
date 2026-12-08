import type { MutableRefObject, RefObject } from "react";
import { EASE, MOTION } from "./motion";
import { moveItem } from "./sidebarOrder";

/**
 * Drag, drop and keyboard reordering (the engine, loaded after first paint) for the sidebar list and the pinned rows.
 *
 * It works on the DOM, not on React state: rows carry data-dnd-id / data-dnd-zone ("list" | "dock"), the
 * dragged element follows the pointer through one transform per frame, neighbours glide to the slot they will
 * occupy through one transform each (only when the target slot changes), and React renders once, on drop. No layout
 * is read while the pointer moves: every rect is measured at pickup and kept in scroll-content coordinates.
 *
 * Mouse and pen drag after a few pixels; touch drags after a long press (a held finger that moves first is a scroll).
 * A long press released without moving opens the row's context menu, like a native list. Alt+Arrow moves the focused
 * row or tile. A drag that ends where it began changes nothing and the element glides back.
 */
export type Zone = "dock" | "list" | "folder";
export type Where = Record<Zone, string[]>;
export type DndAnnounce = { kind: "lift" | "move" | "pin" | "unpin" | "folder" | "unfolder"; id: string; pos: number; total: number; folder?: string };
/** `move`: the row changed folder (`folder` null = back to Messages). Rows inside folders follow recency, so a drop there sets only where it belongs. */
export type DndCommit = { pinned: string[]; list: string[]; move?: { id: string; folder: string | null };
  /** A row placed by hand inside its own section (a folder or Messages): the section's rows in their new order. */
  reorder?: string[] };

export type Options = {
  scrollRef: RefObject<HTMLElement | null>;
  enabled: boolean;
  /** Draggable ids as currently displayed: pinned tiles in order, and the reorderable list rows in order. */
  getIds: () => { pinned: string[]; list: string[]; folder: string[] };
  onCommit: (next: DndCommit) => void;
  /** A row held over a folded folder for a moment opens it (a spring-loaded folder). */
  onSpring: (folder: string) => void;
  onMenu: (id: string, x: number, y: number) => void;
  onAnnounce: (event: DndAnnounce) => void;
  /** Set on a drop so the row-move animation of the list does not replay on top of the settle. */
  skipFlip: MutableRefObject<boolean>;
  /** Changes whenever the displayed order changes; the settle runs after that commit. */
  signature: string;
};

type Rect = { left: number; top: number; width: number; height: number };
/** Viewport tops of the list's direct children at one moment: what the eye sees, before the layout changes under it. */
type Tops = Map<HTMLElement, number>;
export type Pending = { id: string; from?: Rect; source: Zone; target: Zone; reduced: boolean; keyboard?: Map<string, Rect>; tops?: Tops; background?: string };

const LONG_PRESS_MS = 380;
const MOUSE_SLOP = 4;
const TOUCH_SLOP = 9;
const LIFT = 1.02;
const EDGE = 44;
// Attributes, not classes: React owns a row's class and writes it whole when the row turns unread or selected, which would drop the
// drag's classes in the middle of it. It leaves attributes it does not know alone.
const DRAGGING = "data-dnd-dragging";
const SETTLING = "data-dnd-settling";
// Every row gets this while a drag is live; the neighbours' glide is keyed on it. Nothing in the CSS depends on an attribute
// of an ancestor of the list: such a selector makes the browser restyle every element under it (all the cats) on pickup.
const LIVE = "data-dnd-live";
// The dropped element keeps the drag layer while it flies to its slot, so the rows it passes cannot paint over it.
const LANDING = "data-dnd-landing";
// On the section (a folder, or Messages) the held row would move into.
const OVER = "data-dnd-over";
const SPRING_MS = 600;
// With nothing pinned, the top strip of the list (content px) is where a row is pinned.
const PIN_STRIP = 28;

/** What the hook owns across renders and hands to the engine. */
export type DndContext = { live: MutableRefObject<Options>; pending: MutableRefObject<Pending | null>; settleTimer: MutableRefObject<number | undefined>; relayout: MutableRefObject<(() => void) | null> };

const unmark = (el: Element, ...names: string[]) => names.forEach(name => el.removeAttribute(name));
/** The row's place in the list's layout: transforms, glides and the scroll do not change it. */
function layoutTop(list: HTMLElement, el: HTMLElement) { let top = 0; for (let node: HTMLElement | null = el; node && node !== list && list.contains(node); node = node.offsetParent as HTMLElement | null) top += node.offsetTop; return top; }
const sameWhere = (a: Where, b: Where) => a.dock.join("\n") === b.dock.join("\n") && a.list.join("\n") === b.list.join("\n");
/** Where the visible direct children of the list are on screen now; `skip` leaves out the element that has its own motion.
 *  `inside` adds the pinned rows, which are one level down: a drop that lands before they finished gliding lets them glide on. */
function flowTops(scroller: HTMLElement, skip: Array<Element | null>, inside: Element | null = null): Tops {
  const box = scroller.getBoundingClientRect();
  const tops: Tops = new Map();
  // A section (a folder, Messages) is not one block: its label and rows each glide, as they did when they sat in the list itself.
  const flow = (Array.from(scroller.children) as HTMLElement[]).flatMap(child => child.hasAttribute("data-dnd-target") ? Array.from(child.children) as HTMLElement[] : [child]);
  for (const child of [...flow, ...Array.from(inside?.querySelectorAll<HTMLElement>("[data-dnd-id]") ?? [])]) {
    if (skip.includes(child)) continue;
    const r = child.getBoundingClientRect();
    // A screen above and below too: a row that the change brings into view glides in with the rest.
    if (r.height > 0 && r.bottom > box.top - box.height && r.top < box.bottom + box.height) tops.set(child, r.top);
  }
  return tops;
}

const glides = new WeakMap<HTMLElement, Animation[]>();
function glide(el: HTMLElement, delta: number) {
  const animation = el.animate([{ transform: `translateY(${delta}px)` }, { transform: "translateY(0)" }], { duration: MOTION.base, easing: EASE.out, composite: "add" });
  glides.set(el, [...(glides.get(el) ?? []), animation]);
}
/** The layout moved under what was on screen (the pin zone opened or closed, rows closed a gap): each child glides from where it was seen. */
function glideFrom(tops: Tops, reduced: boolean) {
  if (reduced) return;
  // Added to the row's own transform, not in its place: a row can be told to make room (an inline transform and its transition) while the
  // pickup's glide still runs, and a glide that replaced it would hide that move and then snap.
  // A glide still under way (a drop right behind the pickup) would be read as part of the new place: its end is what counts.
  tops.forEach((_top, child) => { glides.get(child)?.forEach(animation => animation.cancel()); glides.delete(child); });
  tops.forEach((top, child) => {
    if (!child.isConnected) return;
    const delta = top - child.getBoundingClientRect().top;
    if (Math.abs(delta) > 1) glide(child, delta);
  });
}

const reducedMotion = () => typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;

export function settleSidebarDnd(scroller: HTMLElement, ctx: DndContext) {
  const { pending, settleTimer } = ctx;
  const p = pending.current;
  pending.current = null;
  window.clearTimeout(settleTimer.current);
  const items = Array.from(scroller.querySelectorAll<HTMLElement>("[data-dnd-id]"));
  // The rows carry a CSS transition on transform, background and shadow. Clearing the drag's inline transform with it live
  // would start a transition from the lifted pose, and the rect read below would be the lifted pose instead of the slot.
  items.forEach(el => { el.style.transition = "none"; el.style.transform = ""; unmark(el, DRAGGING, SETTLING, LIVE); });
  scroller.closest<HTMLElement>(".contact-pane")?.querySelector("[data-dnd-dropzone]")?.removeAttribute("data-dnd");
  const find = (id: string) => scroller.querySelector<HTMLElement>(`[data-dnd-id="${CSS.escape(id)}"]`);
  const el = p ? find(p.id) : null;
  // Every read happens here, in the final layout with the zone closed, before any animation starts.
  const to = el?.getBoundingClientRect();
  const resting = el ? getComputedStyle(el).backgroundColor : "";
  if (to) void to.top;
  items.forEach(item => { item.style.transition = ""; });
  if (!p) return;
  if (p.keyboard) {
    el?.focus({ preventScroll: true });
    el?.scrollIntoView({ block: "nearest" });
    if (p.reduced) return;
    scroller.querySelectorAll<HTMLElement>("[data-dnd-zone='dock']").forEach(tile => {
      const before = p.keyboard!.get(tile.dataset.dndId!);
      if (!before) return;
      const now = tile.getBoundingClientRect();
      const dx = before.left - now.left, dy = before.top - now.top;
      if (Math.abs(dx) + Math.abs(dy) > 1) tile.animate([{ transform: `translate(${dx}px,${dy}px)` }, { transform: "none" }], { duration: MOTION.base, easing: EASE.out });
    });
    return;
  }
  if (p.tops) glideFrom(p.tops, p.reduced);
  if (!el || !to || p.reduced || !p.from) return;
  const dx = p.from.left + p.from.width / 2 - (to.left + to.width / 2);
  const dy = p.from.top + p.from.height / 2 - (to.top + to.height / 2);
  el.setAttribute(LANDING, "");
  // A pinned row and a list row are the same size: one that changed group (a new element) lands like one that did not.
  // It stays opaque until it is in its slot, so no other name is ever seen through it; only then does its fill go.
  const background = p.background ?? resting, total = MOTION.panelIn + MOTION.quick;
  el.animate([
    { transform: `translate(${dx}px,${dy}px) scale(${LIFT})`, boxShadow: "var(--shadow)", backgroundColor: background, easing: EASE.settle },
    { transform: "none", boxShadow: "0 0 0 transparent", backgroundColor: background, offset: MOTION.panelIn / total, easing: EASE.out },
    { transform: "none", boxShadow: "0 0 0 transparent", backgroundColor: resting },
  ], { duration: total });
  window.setTimeout(() => el.removeAttribute(LANDING), MOTION.panelIn);
}


/** Attach drag, long-press and keyboard handling to the sidebar list. Returns the detach function. */
export function mountSidebarDnd(scroller: HTMLElement, ctx: DndContext): () => void {
  const { live, pending, settleTimer } = ctx;
  const settle = (target: HTMLElement) => settleSidebarDnd(target, ctx);
  const pane = scroller.closest<HTMLElement>(".contact-pane");
  const zone = pane?.querySelector<HTMLElement>("[data-dnd-dropzone]") ?? null;

  type Down = { id: string; zone: Zone; x: number; y: number; pointerId: number; type: string; timer?: number; pressed: boolean };
  /** A section a row can move into: a folder ("folder:<id>") or Messages ("plain"), in scroll-content coordinates. */
  type Target = { key: string; el: HTMLElement; top: number; bottom: number };
  type Drag = {
    id: string; source: Zone; el: HTMLElement; pointerId: number;
    startX: number; startY: number; startScroll: number; px: number; py: number;
    srect: DOMRect; rects: Map<string, Rect>; els: Map<string, HTMLElement>;
    orig: Where; hyp: Where; key: string; dockBox: Rect | null; shown: Map<string, string>; offs: Map<string, number>;
    /** Layout shift the pin zone's opening put under the lifted row: the row's transform takes it back out. */
    shift: number; zoneBottom: number;
    type: string; reduced: boolean;
    targets: Target[]; home: string; move: string; overEl: HTMLElement | null; spring?: number;
    /** The rows of the held row's own section, in order, and where they would be after the drop. */
    sec: string[]; secHyp: string[];
  };
  let down: Down | null = null;
  let drag: Drag | null = null;
  let raf = 0;
  /** Ends a glide back that is still under way. */
  let closeRevert: (() => void) | null = null;
  // The click that follows a release belongs to the drag, not to whatever is under the finger afterwards (a menu may have just opened there).
  let swallowUntil = 0;

  const idsOf = (): Where => { const { pinned, list, folder } = live.current.getIds(); return { dock: [...pinned], list: [...list], folder: [...folder] }; };
  const zoneOf = (where: Where, id: string): Zone | null => where.dock.includes(id) ? "dock" : where.list.includes(id) ? "list" : where.folder.includes(id) ? "folder" : null;
  const measureTargets = (srect: DOMRect, scrollTop: number): Target[] => Array.from(scroller.querySelectorAll<HTMLElement>("[data-dnd-target]")).map(el => {
    const r = el.getBoundingClientRect();
    return { key: el.dataset.dndTarget!, el, top: r.top - srect.top + scrollTop, bottom: r.bottom - srect.top + scrollTop };
  });

  function removeListeners() {
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", onUp);
    window.removeEventListener("pointercancel", onCancel);
    window.removeEventListener("touchmove", blockTouch);
    window.removeEventListener("selectstart", noSelect);
    window.removeEventListener("keydown", onEscape, true);
    window.removeEventListener("blur", onCancel);
  }

  function noSelect(event: Event) { event.preventDefault(); }
  function blockTouch(event: TouchEvent) { if (drag && event.cancelable) event.preventDefault(); }
  function onEscape(event: KeyboardEvent) { if (event.key === "Escape" && drag) { event.preventDefault(); event.stopPropagation(); finish(false); } }

  function onDown(event: PointerEvent) {
    if (down || drag || !event.isPrimary) return;
    if (event.pointerType === "mouse" && (event.button !== 0 || event.ctrlKey)) return;
    const el = (event.target as Element).closest<HTMLElement>("[data-dnd-id]");
    if (!el || !scroller!.contains(el)) return;
    down = { id: el.dataset.dndId!, zone: el.dataset.dndZone as Zone, x: event.clientX, y: event.clientY, pointerId: event.pointerId, type: event.pointerType, pressed: false };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onCancel);
    window.addEventListener("blur", onCancel);
    if (event.pointerType === "touch") {
      window.addEventListener("touchmove", blockTouch, { passive: false });
      const started = down;
      down.timer = window.setTimeout(() => { if (down === started) { started.pressed = true; begin(); } }, LONG_PRESS_MS);
    }
  }

  function onMove(event: PointerEvent) {
    if (!down || event.pointerId !== down.pointerId) return;
    if (!drag) {
      const moved = Math.hypot(event.clientX - down.x, event.clientY - down.y);
      if (down.type === "touch") { if (moved > TOUCH_SLOP) cancelPress(); }
      else if (moved > MOUSE_SLOP) { begin(); if (!drag) return; }
      else return;
    }
    if (drag) { drag.px = event.clientX; drag.py = event.clientY; schedule(); }
  }

  function cancelPress() {
    if (down?.timer) window.clearTimeout(down.timer);
    down = null;
    removeListeners();
  }

  function onUp(event: PointerEvent) {
    if (!down || event.pointerId !== down.pointerId) return;
    if (!drag) { cancelPress(); return; }
    drag.px = event.clientX; drag.py = event.clientY;
    finish(true);
  }
  function onCancel() { if (drag) finish(false); else cancelPress(); }

  function begin() {
    if (!down || drag) return;
    const el = scroller!.querySelector<HTMLElement>(`[data-dnd-id="${CSS.escape(down.id)}"]`);
    const orig = idsOf();
    closeRevert?.();
    // A row caught while it still lands or glides is the pointer's from now on: an animation would win over the drag's transform.
    el?.getAnimations().forEach(animation => animation.cancel());
    if (!el || !zoneOf(orig, down.id)) { cancelPress(); return; }
    const source = zoneOf(orig, down.id)!;
    // Picking a row up changes no layout: the pinned area only gets a frame while the row is held over it (owner 2026-12-07).
    const row = source !== "dock";
    if (row) zone?.setAttribute("data-dnd", "row");
    const srect = scroller!.getBoundingClientRect();
    const scrollTop = scroller!.scrollTop;
    const shift = 0;
    const zoneBottom = 0;
    const rects = new Map<string, Rect>();
    const els = new Map<string, HTMLElement>();
    scroller!.querySelectorAll<HTMLElement>("[data-dnd-id]").forEach(item => {
      const r = item.getBoundingClientRect();
      rects.set(item.dataset.dndId!, { left: r.left - srect.left, top: r.top - srect.top + scrollTop, width: r.width, height: r.height });
      els.set(item.dataset.dndId!, item);
    });
    const dock = scroller!.querySelector<HTMLElement>("[data-dnd-dock]");
    let dockBox: Rect | null = null;
    if (dock) { const r = dock.getBoundingClientRect(); dockBox = { left: r.left - srect.left, top: r.top - srect.top + scrollTop, width: r.width, height: r.height }; }
    // Measured before the glides start: a gliding section reads where it was, not where it is.
    const targets = measureTargets(srect, scrollTop);
    drag = {
      id: down.id, source, el, pointerId: down.pointerId, startX: down.x, startY: down.y, startScroll: scrollTop,
      px: down.x, py: down.y, srect, rects, els, orig, hyp: { dock: [...orig.dock], list: [...orig.list], folder: [...orig.folder] }, key: "",
      targets, home: el.closest<HTMLElement>("[data-dnd-target]")?.dataset.dndTarget ?? "", move: "", overEl: null, sec: [], secHyp: [],
      dockBox, shown: new Map(), offs: new Map([...els].map(([id, item]) => [id, layoutTop(scroller!, item)])), shift, zoneBottom, type: down.type, reduced: reducedMotion(),
    };
    const homeEl = el.closest<HTMLElement>("[data-dnd-target]");
    if (row && homeEl) { drag.sec = Array.from(homeEl.querySelectorAll<HTMLElement>("[data-dnd-id]")).map(item => item.dataset.dndId!); drag.secHyp = [...drag.sec]; }
    if (down.timer) window.clearTimeout(down.timer);
    el.setAttribute(DRAGGING, "");
    els.forEach(item => item.setAttribute(LIVE, ""));
    if (source === "dock") zone?.setAttribute("data-dnd", "tile");
    window.addEventListener("selectstart", noSelect);
    window.addEventListener("keydown", onEscape, true);
    try { navigator.vibrate?.(8); } catch { /* haptics are optional */ }
    const zoneIds = orig[source];
    live.current.onAnnounce({ kind: "lift", id: drag.id, pos: zoneIds.indexOf(drag.id) + 1, total: zoneIds.length });
    schedule();
  }

  function schedule() { if (!raf) raf = requestAnimationFrame(update); }

  function slot(d: Drag, zone: Zone, index: number): Rect {
    const ids = d.orig[zone];
    if (index < ids.length) return d.rects.get(ids[index])!;
    const last = d.rects.get(ids[ids.length - 1])!;
    const prev = ids.length > 1 ? d.rects.get(ids[ids.length - 2])! : null;
    const stepX = prev ? last.left - prev.left : 0;
    const stepY = prev ? last.top - prev.top : last.height + 2;
    const extra = index - (ids.length - 1);
    return { ...last, left: last.left + stepX * extra, top: last.top + stepY * extra };
  }

  function aim(d: Drag, scrollTop: number): { where: Where; over: "pin" | ""; move: string; sec: string[] } {
    const cx = d.px - d.srect.left;
    const cy = d.py - d.srect.top + scrollTop;
    const { dock, list, folder } = d.orig;
    const middle = (id: string) => { const r = d.rects.get(id); return r ? r.top + r.height / 2 : Infinity; };
    // The section under the pointer, when the row would change section by landing there.
    const section = () => { const t = d.targets.find(t => cy >= t.top && cy <= t.bottom); return t && t.key !== d.home ? t.key : ""; };
    if (d.source !== "dock") {
      // Pinning takes a deliberate reach to the top: over the pinned rows, above the list, or (nothing pinned yet) its first strip.
      const overDock = Boolean(d.dockBox && dock.length && cy >= d.dockBox.top && cy <= d.dockBox.top + d.dockBox.height);
      const overTop = d.py < d.srect.top || (!dock.length && cy < PIN_STRIP);
      if (overDock || overTop) return { where: { dock: [...dock, d.id], list: list.filter(id => id !== d.id), folder: folder.filter(id => id !== d.id) }, over: "pin", move: "", sec: d.sec };
      const into = section();
      if (into) return { where: { dock, list, folder }, over: "", move: into, sec: d.sec };
      // Inside its own section the row takes the slot under the pointer.
      const others = d.sec.filter(id => id !== d.id);
      const at = others.filter(id => middle(id) < cy).length;
      return { where: { dock, list, folder }, over: "", move: "", sec: moveItem(others.concat(d.id), others.length, at) };
    }
    const dockBottom = d.dockBox ? d.dockBox.top + d.dockBox.height : 0;
    if (cy <= dockBottom + 12) {
      let best = 0, bestDistance = Infinity;
      dock.forEach((id, index) => {
        const r = d.rects.get(id)!;
        const distance = Math.hypot(cx - (r.left + r.width / 2), cy - (r.top + r.height / 2));
        if (distance < bestDistance) { best = index; bestDistance = distance; }
      });
      return { where: { dock: moveItem(dock, dock.indexOf(d.id), best), list, folder }, over: "", move: "", sec: d.sec };
    }
    // A pinned row dropped on a folder leaves the pins and goes into the folder.
    const into = section();
    if (into.startsWith("folder:")) return { where: { dock: dock.filter(id => id !== d.id), list, folder }, over: "", move: into, sec: d.sec };
    const at = list.filter(id => middle(id) < cy).length;
    return { where: { dock: dock.filter(id => id !== d.id), list: moveItem([...list, d.id], list.length, at), folder }, over: "", move: "", sec: d.sec };
  }

  function update() {
    raf = 0;
    const d = drag;
    if (!d) return;
    const scrollTop = scroller!.scrollTop;
    const dx = d.px - d.startX;
    const dy = d.py - d.startY + (scrollTop - d.startScroll) - d.shift;
    d.el.style.transform = `translate3d(${dx}px,${dy}px,0) scale(${LIFT})`;
    const { where, over, move, sec } = aim(d, scrollTop);
    const key = `${where.dock.join(",")}|${where.list.join(",")}|${move}|${sec.join(",")}`;
    if (key !== d.key) {
      d.key = key;
      d.hyp = where;
      d.move = move;
      d.secHyp = sec;
      zone?.setAttribute("data-dnd-over", over);
      const target = move ? d.targets.find(t => t.key === move)!.el : null;
      if (target !== d.overEl) { d.overEl?.removeAttribute(OVER); target?.setAttribute(OVER, ""); d.overEl = target; }
      window.clearTimeout(d.spring);
      if (target?.hasAttribute("data-folded")) d.spring = window.setTimeout(() => { if (drag === d && d.move === move) live.current.onSpring(move.slice("folder:".length)); }, SPRING_MS);
      for (const [id, el] of d.els) {
        if (id === d.id) continue;
        let value = "";
        const inSec = d.sec.indexOf(id);
        if (inSec >= 0 && d.source !== "dock") {
          // A row of the held row's section makes room: it takes the slot of the row it moves to.
          const to = sec.indexOf(id);
          const a = d.rects.get(d.sec[inSec]), b = to >= 0 ? d.rects.get(d.sec[to]) : undefined;
          if (to !== inSec && a && b) value = `translate3d(0,${b.top - a.top}px,0)`;
        } else {
          const zone = zoneOf(d.orig, id)!;
          const from = d.orig[zone].indexOf(id), to = where[zone].indexOf(id);
          if (from !== to && to >= 0) {
            const a = slot(d, zone, from), b = slot(d, zone, to);
            value = `translate3d(${b.left - a.left}px,${b.top - a.top}px,0)`;
          }
        }
        if (d.shown.get(id) !== value) { d.shown.set(id, value); el.style.transform = value; }
      }
    }
    let speed = 0;
    const top = d.py - d.srect.top, bottom = d.srect.bottom - d.py;
    if (top < EDGE) speed = -Math.ceil((EDGE - Math.max(0, top)) / EDGE * 14);
    else if (bottom < EDGE) speed = Math.ceil((EDGE - Math.max(0, bottom)) / EDGE * 14);
    if (speed && !d.reduced) {
      const before = scroller!.scrollTop;
      scroller!.scrollTop = before + speed;
      if (scroller!.scrollTop !== before) schedule();
    }
  }

  /** React drew another order while a row is held (a message moved a conversation up): take the new places in, with the held row still
   *  under the pointer and the others gliding to where they now are. */
  function relayout() {
    const d = drag;
    if (!d) return;
    const orig = idsOf();
    if (!d.el.isConnected || zoneOf(orig, d.id) !== d.source) { finish(false); return; }
    const rects = new Map<string, Rect>(), els = new Map<string, HTMLElement>(), offs = new Map<string, number>();
    scroller!.querySelectorAll<HTMLElement>("[data-dnd-id]").forEach(item => {
      const id = item.dataset.dndId!, top = layoutTop(scroller!, item), known = d.els.get(id) === item;
      const r = item.getBoundingClientRect(), delta = known ? top - d.offs.get(id)! : 0;
      rects.set(id, known ? { ...d.rects.get(id)!, top: d.rects.get(id)!.top + delta } : { left: r.left - d.srect.left, top: r.top - d.srect.top + scroller!.scrollTop, width: r.width, height: r.height });
      els.set(id, item);
      offs.set(id, top);
      item.setAttribute(LIVE, "");
      if (item === d.el) d.shift += delta;
      else if (Math.abs(delta) > 1 && !d.reduced) glide(item, -delta);
    });
    const at = (el: Element) => { const r = el.getBoundingClientRect(); return { left: r.left - d.srect.left, top: r.top - d.srect.top + scroller!.scrollTop, width: r.width, height: r.height }; };
    const dock = scroller!.querySelector("[data-dnd-dock]");
    const box = zone && d.source !== "dock" ? at(zone) : null;
    // The section may have gained or lost rows (a push moved one in or out): the held row's section is read again.
    const homeEl = d.el.closest<HTMLElement>("[data-dnd-target]");
    const sec = d.source !== "dock" && homeEl ? Array.from(homeEl.querySelectorAll<HTMLElement>("[data-dnd-id]")).map(item => item.dataset.dndId!) : [];
    Object.assign(d, { sec, secHyp: [...sec], rects, els, offs, orig, hyp: { dock: [...orig.dock], list: [...orig.list], folder: [...orig.folder] }, key: "", dockBox: dock ? at(dock) : null, zoneBottom: box ? box.top + box.height : 0, targets: measureTargets(d.srect, scroller!.scrollTop) });
    update();
  }

  function finish(commit: boolean) {
    const d = drag, press = down;
    if (raf) { cancelAnimationFrame(raf); raf = 0; }
    // A release right behind the last move: the target is worked out for where the pointer is now, not for the last frame drawn.
    if (commit && d) { update(); if (raf) { cancelAnimationFrame(raf); raf = 0; } }
    removeListeners();
    drag = null; down = null;
    if (!d || !press) return;
    swallowUntil = performance.now() + (press.type === "touch" ? 400 : 60);
    zone?.removeAttribute("data-dnd-over");
    d.overEl?.removeAttribute(OVER);
    window.clearTimeout(d.spring);
    const moved = Math.hypot(d.px - d.startX, d.py - d.startY) > 6;
    const reordered = !d.move && d.secHyp.join(",") !== d.sec.join(",") && sameWhere(d.hyp, d.orig);
    const changed = commit && (!sameWhere(d.hyp, d.orig) || Boolean(d.move) || reordered);
    if (commit && press.type === "touch" && !moved) {
      // A long press that never moved: show the row's menu instead of leaving it lifted.
      revert(d);
      live.current.onMenu(d.id, d.px, d.py);
      return;
    }
    if (!changed) { revert(d); return; }
    const from = d.el.getBoundingClientRect();
    const folderId = d.move.startsWith("folder:") ? d.move.slice("folder:".length) : null;
    const target: Zone = d.move ? (folderId ? "folder" : "list") : zoneOf(d.hyp, d.id)!;
    pending.current = { id: d.id, from, source: d.source, target, reduced: d.reduced, tops: flowTops(scroller!, [d.el, zone], zone), background: getComputedStyle(d.el).backgroundColor };
    live.current.skipFlip.current = true;
    if (d.move) {
      const left = d.home.startsWith("folder:") ? d.home.slice("folder:".length) : undefined;
      live.current.onAnnounce({ kind: folderId ? "folder" : "unfolder", id: d.id, pos: 0, total: 0, folder: folderId ?? left });
      live.current.onCommit({ pinned: d.hyp.dock, list: d.hyp.list, move: { id: d.id, folder: folderId } });
    } else if (reordered) {
      live.current.onAnnounce({ kind: "move", id: d.id, pos: d.secHyp.indexOf(d.id) + 1, total: d.secHyp.length });
      live.current.onCommit({ pinned: d.hyp.dock, list: d.hyp.list, reorder: d.secHyp });
    } else {
      const ids = d.hyp[target];
      live.current.onAnnounce({ kind: d.source === target ? "move" : target === "dock" ? "pin" : "unpin", id: d.id, pos: ids.indexOf(d.id) + 1, total: ids.length });
      live.current.onCommit({ pinned: d.hyp.dock, list: d.hyp.list });
    }
    // If the commit renders nothing new, do not leave the rows displaced.
    settleTimer.current = window.setTimeout(() => { if (pending.current && scroller) settle(scroller); }, 400);
  }

  function revert(d: Drag) {
    zone?.removeAttribute("data-dnd-over");
    d.overEl?.removeAttribute(OVER);
    d.el.setAttribute(SETTLING, "");
    d.els.forEach(el => { el.style.transform = ""; });
    // The pane stays in drag mode for the glide back: the frame keeps its hint so the rows glide to slots that do not move;
    // the hint closes after, with the rows gliding up behind it.
    const close = () => {
      window.clearTimeout(timer);
      closeRevert = null;
      const lifted = getComputedStyle(d.el).backgroundColor;
      d.els.forEach(el => unmark(el, DRAGGING, SETTLING, LIVE));
      // It is in its slot and covers no other row: only now does its fill go.
      if (!d.reduced) d.el.animate([{ backgroundColor: lifted }, { backgroundColor: getComputedStyle(d.el).backgroundColor }], { duration: MOTION.quick, easing: EASE.out });
      const seen = flowTops(scroller!, [zone]);
      zone?.removeAttribute("data-dnd");
      glideFrom(seen, d.reduced);
    };
    const timer = window.setTimeout(close, d.reduced ? 0 : MOTION.panelIn);
    closeRevert = close;
  }

  function onClickCapture(event: MouseEvent) {
    if (performance.now() < swallowUntil) { event.preventDefault(); event.stopPropagation(); }
  }
  function onContextMenuCapture(event: MouseEvent) {
    // A long press fires the native menu on some phones; the press owns that gesture.
    if (drag || (down && down.type === "touch")) { event.preventDefault(); event.stopPropagation(); }
  }
  function onDragStart(event: Event) { if ((event.target as Element).closest("[data-dnd-id]")) event.preventDefault(); }

  function onKeyDown(event: KeyboardEvent) {
    // The Menu key and Shift+F10 open the row's menu; some platforms never send a contextmenu event for them.
    if (event.key === "ContextMenu" || (event.key === "F10" && event.shiftKey)) {
      const target = (event.target as Element).closest<HTMLElement>("[data-dnd-id]");
      if (!target || !scroller!.contains(target)) return;
      const r = target.getBoundingClientRect();
      event.preventDefault();
      live.current.onMenu(target.dataset.dndId!, r.left + Math.min(40, r.width / 2), r.top + r.height / 2);
      return;
    }
    if (!event.altKey || event.ctrlKey || event.metaKey || drag) return;
    const el = (event.target as Element).closest<HTMLElement>("[data-dnd-id]");
    if (!el || !scroller!.contains(el)) return;
    const zone = el.dataset.dndZone as Zone;
    const step = ({ ArrowUp: -1, ArrowLeft: -1, ArrowDown: 1, ArrowRight: 1 } as Record<string, number>)[event.key];
    // List rows follow recency; only pinned tiles take a manual order.
    if (!step || zone !== "dock") return;
    event.preventDefault();
    const where = idsOf();
    const ids = where[zone];
    const from = ids.indexOf(el.dataset.dndId!);
    const to = from + step;
    if (from < 0 || to < 0 || to >= ids.length) return;
    const next = { ...where, [zone]: moveItem(ids, from, to) } as Where;
    const keyboard = new Map<string, Rect>();
    scroller!.querySelectorAll<HTMLElement>("[data-dnd-zone='dock']").forEach(tile => { const r = tile.getBoundingClientRect(); keyboard.set(tile.dataset.dndId!, { left: r.left, top: r.top, width: r.width, height: r.height }); });
    pending.current = { id: el.dataset.dndId!, source: zone, target: zone, reduced: reducedMotion(), keyboard };
    live.current.onAnnounce({ kind: "move", id: el.dataset.dndId!, pos: to + 1, total: ids.length });
    live.current.onCommit({ pinned: next.dock, list: next.list });
    settleTimer.current = window.setTimeout(() => { if (pending.current && scroller) settle(scroller); }, 400);
  }

  ctx.relayout.current = relayout;
  scroller.addEventListener("pointerdown", onDown);
  window.addEventListener("click", onClickCapture, true);
  scroller.addEventListener("contextmenu", onContextMenuCapture, true);
  scroller.addEventListener("dragstart", onDragStart);
  scroller.addEventListener("keydown", onKeyDown);
  scroller.dataset.dndReady = "1";
  return () => {
    delete scroller.dataset.dndReady;
    ctx.relayout.current = null;
    scroller.removeEventListener("pointerdown", onDown);
    window.removeEventListener("click", onClickCapture, true);
    scroller.removeEventListener("contextmenu", onContextMenuCapture, true);
    scroller.removeEventListener("dragstart", onDragStart);
    scroller.removeEventListener("keydown", onKeyDown);
    if (down?.timer) window.clearTimeout(down.timer);
    if (raf) cancelAnimationFrame(raf);
    removeListeners();
    if (drag) { drag.el.style.transform = ""; drag.els.forEach(el => { el.style.transform = ""; unmark(el, DRAGGING, LIVE); }); }
    zone?.removeAttribute("data-dnd");
  };

}
