import { desktopState, updateDesktopState } from "./desktop";
import { useCallback, useLayoutEffect, useRef, useState } from "react";
import type { Conversation, Message } from "./types";
import { cascadeRoom, fadeArrival, holdArrivalCascade, playArrivalCascade } from "./motion/arrival";

/** Reading positions on the web: kept per tab in sessionStorage, so a refresh returns to where the person was (the Mac app keeps them in its own state). */
const WEB_POSITIONS_KEY = "tofi.readingPositions";
function savedPositions(): Record<string, unknown> {
  if (window.tofiDesktop) return desktopState().readingPositions ?? {};
  try { const raw = sessionStore()?.getItem(WEB_POSITIONS_KEY); const parsed: unknown = raw ? JSON.parse(raw) : null; return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed as Record<string, unknown> : {}; } catch { return {}; }
}
let webSaveTimer = 0;
const sessionStore = () => { try { return typeof window.sessionStorage === "undefined" ? null : window.sessionStorage; } catch { return null; } };
let webPending: Record<string, unknown> | null = null;
function flushWebPositions() {
  if (webSaveTimer && typeof clearTimeout === "function") clearTimeout(webSaveTimer);
  webSaveTimer = 0;
  if (!webPending) return;
  try { sessionStore()?.setItem(WEB_POSITIONS_KEY, JSON.stringify(webPending)); } catch { /* storage full or blocked: positions stay in memory */ }
  webPending = null;
}
function savePositions(positions: Record<string, unknown>) {
  if (window.tofiDesktop) { updateDesktopState({ readingPositions: positions }); return; }
  webPending = positions;
  if (typeof setTimeout !== "function") { flushWebPositions(); return; }
  if (!webSaveTimer) webSaveTimer = setTimeout(flushWebPositions, 250) as unknown as number;
}
if (typeof window !== "undefined" && typeof window.addEventListener === "function") window.addEventListener("pagehide", flushWebPositions);

interface Options {
  conversation?: Conversation;
  messages: Message[];
  ready: boolean;
  hasMore: boolean;
  loadingOlder: boolean;
  mobileList: boolean;
  loadOlder: () => Promise<boolean>;
  markRead: (conversationId: string, seq: number) => void;
  /** Runs before a visit is first positioned, so the DOM-side layout marks (bubble runs, speaker gaps) change heights before the target offset is measured. */
  beforeFirstPosition?: () => void;
}

interface Visit {
  id: string;
  readSeq: number;
  entryMax: number | null;
  resume: ViewSnapshot | null;
  positioned: boolean;
  /** Where the visit lands: on the newest messages (so only they need to be drawn first) or somewhere else. Decided once the page is loaded. */
  landing: "bottom" | "elsewhere" | null;
  atBottom: boolean;
  nearBottom: boolean;
  width: number;
  height: number;
  /** The message list's own width at the last sync (-1 before the first): a widget opening beside it narrows the column without resizing the pane. */
  listWidth: number;
  /** Content height at the last position sync, before any pending native scroll/resize notifications. */
  contentHeight: number;
  baseline: number;
  detached: boolean;
  resumeIntent: boolean;
  lastScrollTop: number;
  prepend: { top: number; height: number; anchorSeq: number; anchorOffset: number } | null;
  followNext: boolean;
  loadingBoundary: boolean;
  boundaryFailed: boolean;
  hold: { node: HTMLElement; offset: number; until: number } | null;
  glide: Glide | null;
  lastGrowth: number;
  /** Where the following pane last sat at the bottom. A momentary shrink clamps scrollTop; the glide resumes from here, not from the clamp. */
  bottomTop: number;
  /** The frame in which scrollTop was found clamped below bottomTop; -1 when it is not. */
  dipFrame: number;
  /** When the position was first established; late layout right after it is part of arriving, not of reading. */
  positionedAt: number;
  /** The newest record seen at the last position(): a changed id with the reader's own message means they just sent. */
  lastRecordId: string;
  /** The pane's distance from the bottom at the last sync, i.e. before whatever has just arrived grew it. */
  distance: number;
  /** When the reader last scrolled away on purpose; an arrival never pulls them back within a moment of that. */
  gestureAt: number;
  /** A primary press on the content that is still down: the pane holds still until it is released (see onPress). */
  press: { id: number; top: number; following: boolean } | null;
  /** The list's last block and its top in the pane at the last sync: the anchor that keeps the newest content still while growth lands above it. */
  tail: [Element, number] | null;
  /** A bottom landing stays hidden until this time while late layout (the rest of the page, fonts, images) settles, pinned to the bottom. */
  settleUntil: number;
  /** An automatic older-page load failed: no retry until the reader scrolls away from the top and back. */
  olderBlocked: boolean;
}

/** The message list's last block. While the reader follows the bottom it is what they are looking at. */
const tailOf = (el: HTMLElement) => el.querySelector(".message-list")?.lastElementChild ?? null;
const topIn = (el: HTMLElement, node: Element) => node.getBoundingClientRect().top - el.getBoundingClientRect().top;

/** A follow-bottom scroll tween in flight. The target is read live every frame, so growth that lands mid-glide is followed. */
interface Glide { raf: number; from: number; start: number; duration: number; height: number; fresh: boolean; }

// A disclosure the reader opens grows the page under their pointer; follow-bottom
// must not chase that growth. Hold the clicked row in place while it settles.
const HOLD_MS = 900;
// A restored reading position is held the same way while the page settles: WebKit has no native scroll
// anchoring, so content that lays out above the anchor just after the restore would otherwise push the
// reader to a neighbouring message.
const RESTORE_HOLD_MS = 600;
// A conversation opened at its newest messages is kept hidden this long after it is positioned, pinned to the bottom, so the
// rest of the page drawing in above it never shows as the pane moving up and down (owner 2026-12-04).
const SETTLE_MS = 220;
// A saved reading position is used only for a recent visit with nothing new since: otherwise the conversation opens at the bottom.
const RESUME_MAX_AGE_MS = 30 * 60_000;
// Older history loads by itself once the reader is this close to the top.
const OLDER_PREFETCH_PX = 900;
// The longest a loaded conversation may stay hidden while it waits for its position.
const SAFETY_MS = 200;
// Arrival glide: content above a newly arrived block rides up with a scroll tween instead of jumping. A whole message
// arriving uses --m-base; growth that follows a streaming draft is a shorter hop so the pane never trails the text.
// One frame never moves more than GLIDE_STEP_MAX px, and a hop longer than GLIDE_SPAN_MAX px jumps the excess first.
export const GLIDE_MS = 220;
export const GLIDE_STREAM_MS = 120;
const GLIDE_STEP_MAX = 24;
// A hop this short (a receipt row, a status line settling) is not worth animating and must not trail the content it follows.
const GLIDE_MIN_GAP = 12;
const GLIDE_SPAN_MAX = 300;
// Growth this soon after a conversation is positioned (late fonts, images, a reconcile) lands instantly: it is part of
// opening the conversation, which must already sit at the bottom on its first painted frame.
const GLIDE_SETTLE_MS = 600;
// A second growth within this window of the previous one is a stream, not a fresh arrival.
const GLIDE_STREAM_WINDOW_MS = 400;
// A reader this close to the bottom (a fifth of the pane, 96-200 px) is still reading the conversation's end: a reply that
// arrives brings itself into view instead of leaving a "new message" pill, even if a small scroll had detached them. A reader
// further up is never moved. A deliberate scroll away in the last FOLLOW_GESTURE_MS is respected whatever the distance.
const FOLLOW_ZONE_RATIO = 0.2, FOLLOW_ZONE_MIN = 96, FOLLOW_ZONE_MAX = 200;
const FOLLOW_GESTURE_MS = 600;
const followZone = (el: HTMLElement) => Math.min(FOLLOW_ZONE_MAX, Math.max(FOLLOW_ZONE_MIN, el.clientHeight * FOLLOW_ZONE_RATIO));
// A frame clock: the token changes once per painted frame, so two reads with the same token happened before any paint.
let frameToken = 0, frameArmed = false;
function currentFrame() {
  if (!frameArmed) { frameArmed = true; requestAnimationFrame(() => { frameToken++; frameArmed = false; }); }
  return frameToken;
}
const easeInOutSine = (p: number) => -(Math.cos(Math.PI * p) - 1) / 2;
const reducedMotion = () => typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

interface ViewSnapshot {
  anchorSeq: number;
  anchorOffset: number;
  entryMax: number | null;
  atBottom: boolean;
  detached: boolean;
  /** Newest seq loaded and the time when the position was saved: a newer message or an old visit discards the position. */
  lastSeq?: number;
  savedAt?: number;
}

function captureViewSnapshot(el: HTMLDivElement, visit: Visit): ViewSnapshot {
  const containerTop = el.getBoundingClientRect().top;
  const nodes = Array.from(el.querySelectorAll<HTMLElement>("[data-message-seq]"));
  const node = nodes.find(candidate => candidate.getBoundingClientRect().bottom > containerTop + 1) ?? nodes[nodes.length - 1];
  const anchorSeq = node ? Number(node.dataset.messageSeq ?? 0) : 0;
  return {
    anchorSeq: Number.isFinite(anchorSeq) ? anchorSeq : 0,
    anchorOffset: node ? node.getBoundingClientRect().top - containerTop : 0,
    entryMax: visit.entryMax,
    atBottom: visit.atBottom,
    detached: visit.detached,
    lastSeq: Math.max(0, ...nodes.map(candidate => Number(candidate.dataset.messageSeq) || 0)),
    savedAt: Date.now(),
  };
}

export function useConversationScroll(options: Options) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const latest = useRef(options);
  latest.current = options;
  const visit = useRef<Visit | null>(null);
  const snapshots = useRef(new Map<string, ViewSnapshot>(Object.entries(savedPositions()).filter((entry): entry is [string, ViewSnapshot] => { const value = entry[1] as ViewSnapshot; return Boolean(value && Number.isFinite(value.anchorSeq) && Number.isFinite(value.anchorOffset) && typeof value.atBottom === "boolean"); })));
  const [, render] = useState(0);
  const id = options.conversation?.id ?? "";

  const rememberVisit = (candidate: Visit | null) => {
    const el = scrollRef.current;
    if (!el || !candidate?.positioned || !candidate.id) return;
    snapshots.current.set(candidate.id, captureViewSnapshot(el, candidate));
    savePositions(Object.fromEntries([...snapshots.current.entries()].slice(-100)));
  };

  if (visit.current?.id !== id) {
    rememberVisit(visit.current);
    if (visit.current?.glide) { cancelAnimationFrame(visit.current.glide.raf); visit.current.glide = null; }
    const snapshot = id ? snapshots.current.get(id) ?? null : null;
    visit.current = { id, readSeq: options.conversation?.read_seq ?? 0, entryMax: snapshot?.entryMax ?? null,
      resume: snapshot, positioned: false, landing: snapshot ? (snapshot.atBottom ? "bottom" : "elsewhere") : null, atBottom: snapshot?.atBottom ?? true, nearBottom: true, width: 0, height: 0, listWidth: -1,
      contentHeight: 0, baseline: 0, detached: snapshot?.detached ?? false, resumeIntent: false, lastScrollTop: 0,
      prepend: null, followNext: false, loadingBoundary: false, boundaryFailed: false, hold: null, glide: null, lastGrowth: 0, bottomTop: 0, dipFrame: -1, positionedAt: 0, lastRecordId: "", distance: 0, gestureAt: 0, press: null, tail: null, settleUntil: 0, olderBlocked: false };
  }

  const isVisible = useCallback(() => document.visibilityState === "visible" &&
    (!latest.current.mobileList || window.matchMedia("(min-width: 768px)").matches), []);

  const markVisible = useCallback(() => {
    const v = visit.current;
    const o = latest.current;
    if (!v?.positioned || !v.atBottom || !o.ready || !isVisible()) return;
    const seq = o.messages.reduce((max, m) => m.conversation_id === v.id && !m.local ? Math.max(max, m.seq) : max, 0);
    if (seq) o.markRead(v.id, seq);
  }, [isVisible]);

  const syncPosition = useCallback((fromUserScroll = false) => {
    const el = scrollRef.current;
    const v = visit.current;
    if (!el || !v?.positioned) return;
    // A widget or the sidebar opening re-wraps the text beside the pane: the page grows under a reader who did not scroll. That is not
    // leaving the bottom, so a following reader is put back at once instead of being read as scrolled away by the next scroll event.
    const listWidth = el.querySelector<HTMLElement>(".message-list")?.clientWidth ?? -1;
    if (v.atBottom && (v.width !== el.clientWidth || v.height !== el.clientHeight || (v.listWidth >= 0 && listWidth >= 0 && v.listWidth !== listWidth))) el.scrollTop = el.scrollHeight;
    v.width = el.clientWidth;
    v.height = el.clientHeight;
    v.listWidth = listWidth;
    v.contentHeight = el.scrollHeight;
    const distanceFromBottom = el.scrollHeight - el.clientHeight - el.scrollTop;
    // The reader moved the pane during a press (a selection dragged past the edge): there is nothing left to hold.
    if (fromUserScroll && v.press && Math.abs(el.scrollTop - v.press.top) > 2) v.press = null;
    // A glide is following the bottom on purpose: the pane is mid-hop, not scrolled away. So is a press held mid-hop.
    const bottom = distanceFromBottom < 48 || Boolean((v.glide || v.press?.following) && !v.detached);
    // The near-bottom threshold is useful for displaying state, but it cannot
    // cancel an explicit upward gesture. Only an actual return to the bottom
    // may re-enable streaming follow. Allow fractional CSS-pixel rounding at
    // the physical bottom, including a clamped resize/keyboard scroll event.
    const returnedToBottom = distanceFromBottom <= 2;
    if (fromUserScroll && v.detached && returnedToBottom) { v.detached = false; v.bottomTop = el.scrollTop; }
    v.resumeIntent = false;
    v.lastScrollTop = el.scrollTop;
    const tail = tailOf(el);
    v.tail = tail && [tail, topIn(el, tail)];
    const following = !v.detached && bottom;
    const changed = v.atBottom !== following || v.nearBottom !== bottom;
    v.nearBottom = bottom;
    v.atBottom = following;
    v.distance = distanceFromBottom;
    if (following) {
      const seq = latest.current.messages.reduce((max, m) => m.conversation_id === v.id && !m.local ? Math.max(max, m.seq) : max, 0);
      if (v.baseline !== seq) { v.baseline = seq; render(n => n + 1); }
      markVisible();
    }
    if (changed) render(n => n + 1);
    rememberVisit(v);
  }, [markVisible]);

  const stopGlide = useCallback((v: Visit | null, land: boolean) => {
    const glide = v?.glide;
    if (!v || !glide) return;
    cancelAnimationFrame(glide.raf);
    v.glide = null;
    const el = scrollRef.current;
    if (land && el && visit.current === v) el.scrollTop = el.scrollHeight;
  }, []);

  /** Follow the bottom after the page grew. A tween instead of a jump; instant when motion is reduced or the page is hidden. */
  const followBottom = useCallback((el: HTMLDivElement, v: Visit, instant = false, arrival: HTMLElement | null = null) => {
    const target = () => el.scrollHeight - el.clientHeight;
    // A shrink that is undone before the next paint (a draft swapped for its saved message) leaves scrollTop clamped
    // lower; put it back so the pane never dips. A dip that was already painted is left to the glide: restoring it
    // would be a jump.
    const floor = Math.min(v.bottomTop, target());
    if (el.scrollTop < floor - 0.5 && v.dipFrame >= 0 && v.dipFrame === currentFrame()) el.scrollTop = floor;
    // Nothing moves under a press: following resumes after the release.
    if (v.press) return;
    let gap = target() - el.scrollTop;
    if (gap <= 0.5 && !v.glide) return;
    const now = performance.now();
    // A whole message arriving: the messages in view ride the spring-chain cascade, a visual offset, while the scroll lands
    // exactly in the same frame. A block taller than the cascade can carry lands the cascade's share at once and the rest
    // follows as the ordinary glide. Streaming growth, a hop in flight, a hidden page and a pane just opened keep the plain follow.
    if (arrival && !instant && !v.glide && document.visibilityState === "visible" && now - v.positionedAt >= GLIDE_SETTLE_MS && now - v.lastGrowth >= GLIDE_STREAM_WINDOW_MS && gap > GLIDE_MIN_GAP) {
      if (reducedMotion()) fadeArrival(arrival);
      else {
        const shift = Math.min(gap, cascadeRoom(el));
        if (shift > GLIDE_MIN_GAP) {
          el.scrollTop = Math.min(target(), el.scrollTop + shift);
          playArrivalCascade(el, shift);
          gap = target() - el.scrollTop;
          v.bottomTop = Math.max(v.bottomTop, el.scrollTop);
          if (gap <= 0.5) { v.lastGrowth = now; return; }
          // A taller block: the rest of the hop is the ordinary arrival glide below.
        }
      }
    }
    if (instant || reducedMotion() || document.visibilityState !== "visible" || now - v.positionedAt < GLIDE_SETTLE_MS || (!v.glide && gap <= GLIDE_MIN_GAP)) { stopGlide(v, false); el.scrollTop = el.scrollHeight; return; }
    const streaming = now - v.lastGrowth < GLIDE_STREAM_WINDOW_MS;
    const grew = !v.glide || v.glide.height !== el.scrollHeight;
    if (!grew) return;
    v.lastGrowth = now;
    if (gap > GLIDE_SPAN_MAX) el.scrollTop = target() - GLIDE_SPAN_MAX;
    const glide: Glide = v.glide ?? { raf: 0, from: 0, start: 0, duration: 0, height: 0, fresh: true };
    // The clock starts on the first painted frame: the render that brought the block can itself be a long task.
    glide.fresh = true;
    glide.duration = streaming ? GLIDE_STREAM_MS : GLIDE_MS;
    glide.height = el.scrollHeight;
    if (v.glide) return;
    v.glide = glide;
    const frame = (time: number) => {
      const node = scrollRef.current;
      if (v.glide !== glide || !node || visit.current !== v) return;
      const end = node.scrollHeight - node.clientHeight;
      if (glide.fresh) { glide.fresh = false; glide.from = node.scrollTop; glide.start = time; }
      const p = Math.min(1, Math.max(0, (time - glide.start) / glide.duration));
      const wanted = glide.from + (end - glide.from) * easeInOutSine(p);
      const next = Math.min(wanted, node.scrollTop + GLIDE_STEP_MAX);
      node.scrollTop = p >= 1 && end - node.scrollTop <= GLIDE_STEP_MAX ? end : Math.max(next, node.scrollTop);
      // Growth this frame reads first never reaches followBottom (the height already matches), so it is a stream here:
      // without this, the next hop after a quiet-looking gap would glide GLIDE_MS instead of GLIDE_STREAM_MS.
      if (node.scrollHeight > glide.height) v.lastGrowth = performance.now();
      glide.height = node.scrollHeight;
      v.bottomTop = Math.max(v.bottomTop, node.scrollTop);
      if (p >= 1 && Math.abs(end - node.scrollTop) <= 0.5) { v.glide = null; syncPosition(); return; }
      glide.raf = requestAnimationFrame(frame);
    };
    glide.raf = requestAnimationFrame(frame);
  }, [stopGlide, syncPosition]);

  const position = useCallback(() => {
    const el = scrollRef.current;
    const v = visit.current;
    const o = latest.current;
    if (!el || !v || !o.ready || !isVisible()) return;
    const records = o.messages.filter(m => m.conversation_id === v.id);
    const min = records[0]?.seq ?? 0;
    const max = records[records.length - 1]?.seq ?? 0;
    if (v.entryMax === null) v.entryMax = max;
    if (!v.positioned) {
      o.beforeFirstPosition?.();
      stopGlide(v, false);
      // A position saved before something new arrived, or long ago, is not where the reader wants to be: open at the newest.
      if (v.resume && (!v.resume.savedAt || Date.now() - v.resume.savedAt > RESUME_MAX_AGE_MS || max > (v.resume.lastSeq ?? 0))) { v.resume = null; v.landing = "bottom"; }
      const resume = v.resume;
      let resumeNode = resume?.anchorSeq ? el.querySelector<HTMLElement>(`[data-message-seq="${resume.anchorSeq}"]`) : null;
      if (resume && !resume.atBottom && resume.anchorSeq > 0 && !resumeNode) {
        if (v.boundaryFailed) return;
        if (min > resume.anchorSeq && o.hasMore && !o.loadingOlder && !v.loadingBoundary) {
          v.loadingBoundary = true;
          void o.loadOlder().then(ok => {
            if (visit.current !== v) return;
            v.loadingBoundary = false;
            v.boundaryFailed = !ok;
            render(n => n + 1);
          });
        }
        // The anchor is older than everything loaded: keep the restore intent until paging brings it in.
        // This also covers the transient empty page while a switched conversation is loading and prevents
        // an accidental jump to bottom.
        if (records.length === 0 || (min > resume.anchorSeq && (o.hasMore || o.loadingOlder))) return;
        // The anchor's seq is inside the loaded range (or there is no more history) yet it has no node: it is
        // folded, hidden or superseded since the position was saved. Waiting would leave the pane hidden for
        // good, so settle on the nearest rendered message at or after it, and otherwise on the bottom.
        resumeNode = Array.from(el.querySelectorAll<HTMLElement>("[data-message-seq]")).find(node => Number(node.dataset.messageSeq) >= resume.anchorSeq) ?? null;
      }
      // Everything except a recent, unchanged reading position opens at the newest messages (owner 2026-12-04); the unread
      // divider still marks where the new ones start.
      if (resume && !resume.atBottom && resumeNode) {
        el.scrollTop += resumeNode.getBoundingClientRect().top - el.getBoundingClientRect().top - resume.anchorOffset;
        v.hold = { node: resumeNode, offset: resume.anchorOffset, until: performance.now() + RESTORE_HOLD_MS };
      } else {
        el.scrollTop = el.scrollHeight;
        v.settleUntil = performance.now() + SETTLE_MS;
        window.setTimeout(() => { if (visit.current === v) { el.scrollTop = el.scrollHeight; v.settleUntil = 0; render(n => n + 1); } }, SETTLE_MS);
      }
      v.baseline = max;
      v.width = el.clientWidth;
      v.height = el.clientHeight;
      v.positioned = true;
      v.positionedAt = performance.now();
      v.followNext = false;
      v.resume = null;
      v.prepend = null;
      render(n => n + 1);
    } else if (v.settleUntil > performance.now()) {
      // Still hidden while the rest of the page draws in: stay pinned to the bottom.
      stopGlide(v, false);
      el.scrollTop = el.scrollHeight;
      v.prepend = null;
    } else if (v.prepend) {
      stopGlide(v, false);
      const prepend = v.prepend;
      const anchor = prepend.anchorSeq ? el.querySelector<HTMLElement>(`[data-message-seq="${prepend.anchorSeq}"]`) : null;
      if (anchor) {
        el.scrollTop += anchor.getBoundingClientRect().top - el.getBoundingClientRect().top - prepend.anchorOffset;
        // Sender groups and day dividers are re-marked after this commit and the older blocks keep laying out: hold the
        // message the reader is on in place while that settles, so loading older history moves nothing on screen.
        v.hold = { node: anchor, offset: prepend.anchorOffset, until: performance.now() + RESTORE_HOLD_MS };
      } else {
        // Keep the previous height fallback for an empty/transient render.
        el.scrollTop = prepend.top + el.scrollHeight - prepend.height;
      }
      v.prepend = null;
    } else if (v.hold && v.hold.until > performance.now() && v.hold.node.isConnected) {
      stopGlide(v, false);
      el.scrollTop += v.hold.node.getBoundingClientRect().top - el.getBoundingClientRect().top - v.hold.offset;
    } else if (v.followNext) {
      // An explicit jump (send, "latest") lands at once; only organic growth glides.
      stopGlide(v, false);
      el.scrollTop = el.scrollHeight;
      v.followNext = false;
    } else {
      const newest = records[records.length - 1];
      const arrived = Boolean(newest && newest.id !== v.lastRecordId);
      // A reader still near the end of the conversation, even one whose small scroll detached them, gets a reply brought into view.
      if (!v.atBottom && arrived && newest.role !== "user" && v.distance <= followZone(el) && performance.now() - v.gestureAt > FOLLOW_GESTURE_MS) { v.detached = false; v.atBottom = true; }
      if (v.atBottom) {
        // Growth above the newest block (a card or an image filling in, a lazy chunk) is not an arrival. Chromium's scroll anchoring
        // absorbs it; WebKit has none, so the bottom of the chat was pushed down and the follow glide pulled it back: a twitch per
        // late block while a conversation opens. Put the last block back where it was in this same frame; only growth of the last
        // block itself (streaming) or a new block is left to the glide. Not under a press: what is pressed must not move. A glide
        // in flight moves the last block up, which reads as a negative shift and is left alone.
        const tail = v.tail;
        if (tail && !arrived && !v.press && tail[0] === tailOf(el)) {
          const shift = topIn(el, tail[0]) - tail[1];
          if (shift > 0.5) el.scrollTop += shift;
        }
        // The reader's own message lands where they are looking: it arrives by its send flight, not by a scroll.
        const own = newest?.role === "user" && arrived;
        // A whole bot message that was not streamed in place arrives by the cascade.
        const block = arrived && !own ? el.querySelector<HTMLElement>(`[data-message-id="${CSS.escape(newest.id)}"]`) : null;
        const cascade = block && block.classList.contains("new-arrival") && !block.classList.contains("was-streamed") ? block : null;
        followBottom(el, v, own, cascade);
      }
    }
    v.lastRecordId = records[records.length - 1]?.id ?? "";
    if (!v.atBottom) { v.bottomTop = 0; v.dipFrame = -1; }
    else if (el.scrollTop < v.bottomTop - 0.5) {
      const frame = currentFrame();
      if (v.dipFrame < 0) v.dipFrame = frame;
      else if (v.dipFrame !== frame) { v.bottomTop = el.scrollTop; v.dipFrame = -1; }
    } else { v.bottomTop = el.scrollTop; v.dipFrame = -1; }
    syncPosition();
  }, [isVisible, syncPosition, stopGlide, followBottom]);

  useLayoutEffect(() => {
    position();
  });

  // Hard safety: loaded content waits for its first position (hidden, so it never paints in the wrong place),
  // but never longer than SAFETY_MS. If the restore cannot resolve by then, land on the newest messages.
  const safety = useRef<{ visit: Visit; timer: number } | null>(null);
  const armSafety = useCallback(() => {
    const v = visit.current;
    if (!v || v.positioned || !latest.current.ready || safety.current?.visit === v) return;
    if (safety.current) window.clearTimeout(safety.current.timer);
    const timer = window.setTimeout(() => {
      safety.current = null;
      if (visit.current !== v || v.positioned || !latest.current.ready || !isVisible()) return;
      v.resume = null;
      v.followNext = true;
      v.boundaryFailed = false;
      position();
    }, SAFETY_MS);
    safety.current = { visit: v, timer };
  }, [isVisible, position]);
  useLayoutEffect(() => {
    if (safety.current && (safety.current.visit.positioned || safety.current.visit !== visit.current)) { window.clearTimeout(safety.current.timer); safety.current = null; }
    armSafety();
  });
  useLayoutEffect(() => () => { if (safety.current) window.clearTimeout(safety.current.timer); safety.current = null; }, []);

  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const effectVisit = visit.current;
    let touchY = 0;
    let presses = 0;
    const pauseFollow = () => {
      const v = visit.current;
      if (!v?.positioned) return;
      stopGlide(v, false);
      v.bottomTop = 0;
      v.hold = null;
      v.gestureAt = performance.now();
      v.detached = true;
      v.resumeIntent = false;
      v.followNext = false;
      if (v.atBottom) {
        v.atBottom = false;
        render(n => n + 1);
      }
    };
    const resumeFollow = () => {
      const v = visit.current;
      if (v?.positioned && v.detached) v.resumeIntent = true;
    };
    // Any reading gesture takes over from the disclosure hold at once.
    const release = () => { if (visit.current) visit.current.hold = null; };
    // A gesture toward the bottom lets the hop land at once; one away from it (pauseFollow) abandons the hop where it is.
    const land = () => stopGlide(visit.current, true);
    const onWheel = (event: WheelEvent) => {
      release();
      if (event.deltaY < 0) pauseFollow();
      else if (event.deltaY > 0) { land(); resumeFollow(); }
    };
    const onTouchStart = (event: TouchEvent) => { touchY = event.touches[0]?.clientY ?? 0; };
    const onDisclosure = (event: MouseEvent) => {
      const v = visit.current;
      const summary = (event.target as Element | null)?.closest?.("summary");
      if (!v?.positioned || !summary || !el.contains(summary)) return;
      v.hold = { node: summary as HTMLElement, offset: summary.getBoundingClientRect().top - el.getBoundingClientRect().top, until: performance.now() + HOLD_MS };
    };
    const onTouchMove = (event: TouchEvent) => {
      release();
      const y = event.touches[0]?.clientY ?? touchY;
      if (y > touchY) pauseFollow();
      else if (y < touchY) { land(); resumeFollow(); }
      touchY = y;
    };
    const onKey = (event: KeyboardEvent) => {
      if (["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(event.key)) release();
      if (["ArrowUp", "PageUp", "Home"].includes(event.key) || (event.key === " " && event.shiftKey)) pauseFollow();
      else if (["ArrowDown", "PageDown", "End"].includes(event.key) || (event.key === " " && !event.shiftKey)) { land(); resumeFollow(); }
    };
    el.addEventListener("wheel", onWheel, { passive: true });
    el.addEventListener("touchstart", onTouchStart, { passive: true });
    el.addEventListener("touchmove", onTouchMove, { passive: true });
    el.addEventListener("keydown", onKey);
    el.addEventListener("click", onDisclosure, true);
    // Scrollbar drags send no wheel; a pointer press on the pane hands control back too. A press on the pane itself (its
    // scrollbar) lets the hop land. A press on the content must not move what is under it: if the pane jumps between the
    // press and the release, the release lands on another element and the browser sends the click to their common parent,
    // so the click is lost. The hop stops where it is, and a primary press holds the pane and the arrival cascade still
    // until it is released.
    const onPress = (event: PointerEvent) => {
      release();
      // A right or middle press, or a second finger, is not a click on the content: the hop lands as it always did.
      if (event.target === el || event.button !== 0 || !event.isPrimary) { land(); return; }
      const v = visit.current;
      stopGlide(v, false);
      if (v?.positioned) { v.press = { id: ++presses, top: el.scrollTop, following: v.atBottom }; holdArrivalCascade(el, true); }
    };
    // Following resumes a frame after the release, once the click has reached the control that was pressed. A native drag
    // or a context menu (macOS ctrl+click) can swallow the pointerup, so they end the hold too.
    const onRelease = () => {
      const v = visit.current, press = v?.press;
      if (!v || !press) return;
      requestAnimationFrame(() => { if (v.press === press) { v.press = null; holdArrivalCascade(el, false); position(); } });
    };
    el.addEventListener("pointerdown", onPress, true);
    window.addEventListener("pointerup", onRelease, true);
    window.addEventListener("pointercancel", onRelease, true);
    window.addEventListener("dragstart", onRelease, true);
    window.addEventListener("contextmenu", onRelease, true);
    window.addEventListener("blur", onRelease);
    const observer = new ResizeObserver(position);
    observer.observe(el);
    const content = el.querySelector(".message-list");
    if (content) observer.observe(content);
    const onFocus = () => { position(); markVisible(); armSafety(); };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    const desktop = window.matchMedia("(min-width: 768px)");
    desktop.addEventListener("change", onFocus);
    return () => {
      if (visit.current === effectVisit) rememberVisit(effectVisit);
      observer.disconnect();
      el.removeEventListener("wheel", onWheel);
      el.removeEventListener("touchstart", onTouchStart);
      el.removeEventListener("touchmove", onTouchMove);
      el.removeEventListener("keydown", onKey);
      el.removeEventListener("click", onDisclosure, true);
      el.removeEventListener("pointerdown", onPress, true);
      window.removeEventListener("pointerup", onRelease, true);
      window.removeEventListener("pointercancel", onRelease, true);
      window.removeEventListener("dragstart", onRelease, true);
      window.removeEventListener("contextmenu", onRelease, true);
      window.removeEventListener("blur", onRelease);
      if (effectVisit?.press) { effectVisit.press = null; holdArrivalCascade(el, false); }
      stopGlide(effectVisit, false);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
      desktop.removeEventListener("change", onFocus);
    };
  }, [id, options.ready, position, markVisible, armSafety, stopGlide]);

  const preservePrepend = useCallback(() => {
    const el = scrollRef.current;
    const v = visit.current;
    if (el && v?.positioned) {
      const snapshot = captureViewSnapshot(el, v);
      v.prepend = { top: el.scrollTop, height: el.scrollHeight, anchorSeq: snapshot.anchorSeq, anchorOffset: snapshot.anchorOffset };
    }
  }, []);

  const jumpLatest = useCallback(() => {
    const el = scrollRef.current;
    const v = visit.current;
    if (!el || !v) return;
    v.detached = false;
    v.resumeIntent = false;
    // An explicit jump supersedes a pending restore that may be loading
    // older pages for an anchor outside the current page.
    v.resume = null;
    v.hold = null;
    v.followNext = true;
    stopGlide(v, false);
    position();
  }, [position, stopGlide]);

  /** True when the reader has scrolled meaningfully away from the newest message. */
  const awayFromBottom = useCallback(() => {
    const el = scrollRef.current;
    return Boolean(el && el.scrollHeight - el.clientHeight - el.scrollTop > 48);
  }, []);

  /** Older history pages in by itself as the reader nears the top; the prepend anchor keeps what they are reading still. */
  const loadOlderNearTop = useCallback(() => {
    const el = scrollRef.current, v = visit.current, o = latest.current;
    if (!el || !v?.positioned || v.settleUntil > performance.now()) return;
    if (el.scrollTop > OLDER_PREFETCH_PX) { v.olderBlocked = false; return; }
    if (!o.hasMore || o.loadingOlder || v.olderBlocked || v.loadingBoundary) return;
    v.loadingBoundary = true;
    void o.loadOlder().then(ok => {
      if (visit.current !== v) return;
      v.loadingBoundary = false;
      v.olderBlocked = !ok;
      // A short page may leave the reader still near the top: keep going.
      if (ok) requestAnimationFrame(() => loadOlderNearTop());
    });
  }, []);

  const retryBoundary = useCallback(() => {
    if (visit.current) { visit.current.boundaryFailed = false; render(n => n + 1); }
  }, []);

  const current = visit.current;
  const records = options.messages.filter(m => m.conversation_id === id);
  // A visit with no saved position lands on the newest message (owner 2026-11-23); the unread divider still shows above it.
  if (current.landing === null && options.ready && !current.positioned) current.landing = "bottom";
  const firstUnread = records.find(m => m.seq > current.readSeq && m.seq <= (current.entryMax ?? 0) && m.kind !== "notice" && m.kind !== "message_ref");
  const boundaryLoaded = !options.hasMore || (records[0]?.seq ?? 0) <= current.readSeq + 1;
  const unreadSeq = boundaryLoaded ? firstUnread?.seq : undefined;
  const newCount = current.positioned && !current.atBottom
    ? records.filter(m => m.seq > current.baseline && m.role === "assistant" && m.kind !== "notice" && m.kind !== "message_ref").length : 0;
  const onScroll = useCallback(() => {
    const el = scrollRef.current, v = visit.current;
    // Lazy work rows can resize history and trigger native scroll anchoring before ResizeObserver runs.
    // Position that layout first: reading its new bottom gap as a reader's scroll would abandon following,
    // leaving every later streaming delta stranded. Explicit reading gestures still detach in pauseFollow.
    if (el && v?.positioned && el.scrollHeight !== v.contentHeight) position();
    else syncPosition(true);
    loadOlderNearTop();
  }, [position, syncPosition, loadOlderNearTop]);

  // Content that is loaded but not yet positioned must never reach the screen: it would paint at the wrong
  // place and then jump. Only a pending restore that has to page in older history can keep it waiting.
  const unpositioned = options.ready && (!current.positioned || current.settleUntil > performance.now());

  return { scrollRef, onScroll, preservePrepend, jumpLatest, awayFromBottom, unpositioned, unreadSeq, opensAtBottom: current.landing === "bottom", reposition: position,
    showJump: current.positioned && !current.nearBottom, newCount, boundaryError: current.boundaryFailed, retryBoundary, loadOlderNearTop };
}
