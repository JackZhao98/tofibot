// Sidebar drag-to-reorder and pinned tiles, against a mocked API that stores the layout like the server does.
// Covers: drag reorder + persistence across reload, no flash at a drop (size, opacity, avatar, gliding neighbours), the pin drop zone (only while dragging), dropping pins, large tiles,
// tile reorder, unpin by dragging back and by the menu, keyboard moves, touch long-press at 390 px (and that a tap still
// opens the chat), reduced motion, and frame timing of a drag over 60 conversations.
// Synthetic data only. Screenshots go to SIDEBAR_PINS_SHOTS when set.
// Run: PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs npm run test:sidebar-pins
import assert from "node:assert/strict";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { mkdtemp, mkdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { build, preview } from "vite";
import react from "@vitejs/plugin-react";

const pw = await import(process.env.PLAYWRIGHT_MODULE || "playwright");
const ui = dirname(dirname(fileURLToPath(import.meta.url)));
const outDir = await mkdtemp(join(tmpdir(), "tofi-sidebar-pins-"));
await build({ configFile: false, root: ui, plugins: [react()], build: { outDir, emptyOutDir: true }, logLevel: "error" });
const server = await preview({ configFile: false, root: ui, plugins: [react()], build: { outDir }, preview: { host: "127.0.0.1", port: 0 }, logLevel: "error" });
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
// SIDEBAR_PINS_ENGINE=webkit runs the same scenarios in WebKit (Safari's engine); frame timing needs CDP, so it is Chromium only.
const engine = process.env.SIDEBAR_PINS_ENGINE === "webkit" ? "webkit" : "chromium";
const browser = await pw[engine].launch({ headless: true, ...(engine === "chromium" && process.env.CHROME_EXECUTABLE ? { executablePath: process.env.CHROME_EXECUTABLE } : {}) });
console.log(`engine: ${engine}`);
const shots = process.env.SIDEBAR_PINS_SHOTS;
if (shots) await mkdir(shots, { recursive: true });

const INSTANCE = "00000000-0000-4000-8000-000000000002";
const T0 = Date.parse("2026-10-13T10:00:00Z");
const iso = seconds => new Date(T0 + seconds * 1000).toISOString();
const pad = n => String(n).padStart(2, "0");
const COUNT = 60;
const bots = Array.from({ length: COUNT }, (_, i) => ({ id: `bot_${pad(i)}`, name: `Cat ${pad(i)}`, instructions: "Synthetic role", model: "synthetic-model", reasoning_effort: "medium", dm_conversation_id: `dm_${pad(i)}`, created_at: iso(0) }));
// Cat 00 has the newest message, so the recency order is Cat 00, Cat 01, ...
const dms = bots.map((bot, i) => ({ id: bot.dm_conversation_id, kind: "dm", name: bot.name, bot_id: bot.id, bot_ids: [bot.id], updated_at: iso(1000 - i), read_seq: 1, user_visible: true,
  last_message: { id: `m_${i}`, seq: 1, role: "assistant", content: `Synthetic note ${i}`, created_at: iso(1000 - i) } }));
const group = { id: "grp_1", kind: "group", name: "Synthetic Group", bot_ids: ["bot_00", "bot_01"], updated_at: iso(1000 - COUNT), read_seq: 1, user_visible: true, last_message: { id: "m_g", seq: 1, role: "assistant", content: "Synthetic group note", created_at: iso(1000 - COUNT) } };
const baseConvs = [...dms, group];
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

async function open({ reduced = false, viewport = { width: 1180, height: 820 }, touch = false, dms: seed, holdChunk = 0 } = {}) {
  const context = await browser.newContext({ viewport, locale: "en-US", reducedMotion: reduced ? "reduce" : "no-preference", ...(touch ? { hasTouch: true, isMobile: true } : {}) });
  await context.addInitScript(() => {
    try { localStorage.setItem("tofi:appearance", "light"); } catch {}
    window.EventSource = class { constructor() { this.readyState = 1; setTimeout(() => this.onopen?.(new Event("open")), 0); } addEventListener() {} removeEventListener() {} close() { this.readyState = 2; } };
  });
  // Counts which rows React renders (a commit's function components that ran, by the row element they draw), for the "rows that stay do not render" check.
  await context.addInitScript(() => {
    const previous = new Set();
    window.__rowRenders = { on: false, ids: {} };
    const hostId = fiber => { for (let child = fiber.child; child; child = child.child) if (child.tag === 5) return child.stateNode?.dataset?.dndId ?? null; return null; };
    const commit = root => {
      const now = new Set();
      const walk = first => { for (let node = first; node; node = node.sibling) {
        now.add(node);
        // Ran this commit: a fiber object that was not current in the last one, and flagged as performed work.
        if ([0, 11, 14, 15].includes(node.tag) && (node.flags & 1) && !previous.has(node) && window.__rowRenders.on) { const id = hostId(node); if (id) window.__rowRenders.ids[id] = (window.__rowRenders.ids[id] || 0) + 1; }
        if (node.child) walk(node.child);
      } };
      walk(root.current);
      previous.clear(); now.forEach(node => previous.add(node));
    };
    window.__REACT_DEVTOOLS_GLOBAL_HOOK__ = { supportsFiber: true, renderers: new Map(), isDisabled: false, inject: () => 1, onCommitFiberRoot: (_id, root) => commit(root), onCommitFiberUnmount() {}, onScheduleFiberRoot() {}, checkDCE() {}, onPostCommitFiberRoot() {} };
  });
  const page = await context.newPage();
  const errors = [];
  if (process.env.DEBUG_TOUCH || process.env.DEBUG_FRAMES) page.on("console", m => console.log("  [page]", m.text()));
  page.on("pageerror", error => errors.push(error.message));
  // The mock keeps the layout the way the server does: 1-based pin slots and manual order slots.
  const layout = { pinned: [], sort: new Map() };
  const puts = [];
  const convs = seed ?? baseConvs;
  const listing = () => convs.map(c => {
    const pin = layout.pinned.indexOf(c.id) + 1;
    return { ...c, pinned: pin > 0, pin_order: pin, sort_order: layout.sort.get(c.id) ?? 0 };
  });
  await page.route("**/api/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname;
    const json = (body, status = 200) => route.fulfill({ status, json: body });
    if (path.endsWith("/events") || path.includes("/events/")) return route.fulfill({ status: 200, headers: { "content-type": "text/event-stream", "cache-control": "no-cache" }, body: ": synthetic stream\n\n" });
    if (path === "/api/server-info") return json({ service: "tofi", protocol_version: 1, instance_id: INSTANCE, auth: { mode: "none" } });
    if (path === "/api/preferences") return json({ timezone: "UTC", timezone_configured: true, show_activity: false });
    if (path === "/api/config") return json({ model_configured: true, default_model: "synthetic-model", provider: "synthetic" });
    if (path === "/api/bots") return json({ bots });
    if (path === "/api/conversations/order" && request.method() === "PUT") {
      const body = request.postDataJSON();
      puts.push(body);
      if (process.env.SIDEBAR_PINS_PUT_DELAY) await sleep(Number(process.env.SIDEBAR_PINS_PUT_DELAY));
      const known = new Set(convs.map(c => c.id));
      const all = [...body.pinned, ...body.order];
      if (new Set(all).size !== all.length || all.some(id => !known.has(id))) return json({ error: { code: "invalid_layout", message: "invalid" } }, 400);
      layout.pinned = [...body.pinned];
      body.order.forEach((id, index) => layout.sort.set(id, index + 1));
      return json({ layout: [] });
    }
    if (path === "/api/conversations") return json({ conversations: listing() });
    if (path.endsWith("/messages")) return json({ messages: [], drafts: [], has_more: false, event_cursor: 0 });
    if (path.endsWith("/runs")) return json({ runs: [] });
    if (path.endsWith("/memories")) return json({ memories: [] });
    if (path.endsWith("/tools")) return json(url.searchParams.has("run_ids") ? { summaries: [] } : { activities: [], summaries: [], tool_count: 0, has_more: false });
    if (path.endsWith("/schedule-occurrences")) return json({ occurrences: [] });
    if (path.endsWith("/schedules")) return json({ schedules: [] });
    if (path.startsWith("/api/computer")) return json({ owner: null, waiting: [] });
    if (path === "/api/questions") return json({ questions: [] });
    if (path === "/api/mail-drafts") return json({ drafts: [] });
    return json({});
  });
  // holdChunk delays the drag engine's chunk, so a test can act while nothing listens yet.
  if (holdChunk) await page.route(/sidebarDndEngine-[\w-]+\.js/, async route => { await sleep(holdChunk); await route.continue(); });
  await page.goto(origin + "/");
  await page.locator(".conversation-row").first().waitFor();
  if (holdChunk) return { page, context, errors, puts, layout };
  // The drag engine is its own chunk, loaded when the browser is idle after the list mounts.
  await page.waitForFunction(() => document.querySelector(".contact-section")?.getAttribute("data-dnd-ready") === "1", null, { timeout: 8000 });
  await page.waitForTimeout(300);
  return { page, context, errors, puts, layout };
}

// WebKit can answer a reload with "Frame load interrupted" when the app's own startup navigation overlaps it: the page is still loading, so wait for it.
const reload = page => page.reload().catch(async error => { if (!/Frame load interrupted/.test(String(error.message))) throw error; await page.waitForLoadState("load"); });
const names = page => page.locator(".contact-section .conversation-row .contact-name").allInnerTexts();
const pinnedNames = page => page.locator(".pin-tile .contact-name").allInnerTexts();
const rowFor = (page, name) => page.locator(".conversation-row").filter({ has: page.locator(".contact-name", { hasText: name }) }).first();
const tileFor = (page, name) => page.locator(".pin-tile").filter({ has: page.locator(".contact-name", { hasText: name }) }).first();
const centre = async locator => { const b = await locator.boundingBox(); assert.ok(b, "element has a box"); return { x: b.x + b.width / 2, y: b.y + b.height / 2, box: b }; };
async function until(check, what, timeout = 5000) {
  const stop = Date.now() + timeout;
  while (Date.now() < stop) { if (await check()) return; await sleep(40); }
  throw new Error(`timed out waiting for ${what}`);
}
/** Mouse drag in small steps, optionally leaving the button down so the caller can look at the drag state. */
async function dragTo(page, from, to, { steps = 14, hold = false } = {}) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  for (let i = 1; i <= steps; i++) { await page.mouse.move(from.x + (to.x - from.x) * i / steps, from.y + (to.y - from.y) * i / steps); await sleep(12); }
  if (!hold) { await page.mouse.up(); }
}
const paneAttr = (page, name) => page.evaluate(attr => document.querySelector("[data-dnd-dropzone]")?.getAttribute(attr), name);
// The frame around the pinned area is always there once something is pinned; its hint shows only while a row is dragged.
const dropZoneVisible = page => page.locator(".pin-frame-hint").isVisible();
const live = page => page.locator(".contact-section [role=status]").innerText();
const settled = async page => { await page.waitForFunction(() => !document.querySelector("[data-dnd-dragging]") && !document.querySelector("[data-dnd-dropzone][data-dnd]"), null, { timeout: 4000 }); await sleep(350); };

/** Adds window.__eachFrame(read): `read` runs once per frame after every frame callback and the layout, before the paint (a ResizeObserver on a probe
 *  that changes size each frame), until the returned function is called. A message or timer after the frame can see an event the frame has not drawn yet. */
const frameReader = page => page.evaluate(() => {
  window.__eachFrame = read => {
    const probe = document.createElement("div");
    probe.style.cssText = "position:fixed;left:0;top:0;width:1px;height:1px;visibility:hidden;contain:strict";
    document.body.append(probe);
    let on = true, width = 1;
    const observer = new ResizeObserver(() => { if (on) read(); });
    observer.observe(probe);
    const tick = () => { if (!on) return; probe.style.width = `${width = 3 - width}px`; requestAnimationFrame(tick); };
    requestAnimationFrame(tick);
    return () => { on = false; observer.disconnect(); probe.remove(); };
  };
});

/** Samples the rect of [data-dnd-id=id] (and the running animations on it) every animation frame; call before the pointer is released. */
const sampleStart = (page, id) => page.evaluate(sampleId => {
  window.__samples = [];
  window.__upAt = -1;
  window.__sampling = true;
  window.addEventListener("pointerup", () => { if (window.__upAt < 0) window.__upAt = window.__samples.length; }, { capture: true, once: true });
  const t0 = performance.now();
  const tick = () => {
    const el = document.querySelector(`[data-dnd-id="${CSS.escape(sampleId)}"]`);
    const r = el?.getBoundingClientRect();
    const zone = document.querySelector(".pin-dropzone")?.getBoundingClientRect();
    window.__samples.push({ t: performance.now() - t0, rect: r ? { x: r.left, y: r.top, w: r.width, h: r.height } : null, running: el ? el.getAnimations().filter(a => a.playState === "running").length : 0, scroll: document.querySelector(".contact-section").scrollTop, zone: zone ? { top: zone.top, bottom: zone.bottom } : null });
    if (window.__sampling) requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
}, id);
const sampleStop = async page => { await page.evaluate(() => { window.__sampling = false; }); const { frames, upAt } = await page.evaluate(() => ({ frames: window.__samples, upAt: window.__upAt })); return Object.assign(frames, { upAt }); };
/** Release the button a few frames after the sampler started, so the frames before the release are on record. */
const releaseSampled = async (page, id) => { await sampleStart(page, id); await sleep(120); await page.mouse.up(); await sleep(900); return sampleStop(page); };
/** Progress (0..1) of cubic-bezier(.2,.8,.2,1) at time fraction x, found by bisection on the curve's x(s). */
function easeProgress(x) {
  if (x <= 0) return 0;
  if (x >= 1) return 1;
  const at = (s, a, b) => 3 * a * (1 - s) ** 2 * s + 3 * b * (1 - s) * s ** 2 + s ** 3;
  let lo = 0, hi = 1;
  for (let i = 0; i < 40; i++) { const mid = (lo + hi) / 2; if (at(mid, .2, .2) < x) lo = mid; else hi = mid; }
  return at((lo + hi) / 2, .8, 1);
}
/** The settle must end where it ends: the last frame of the animation and the resting rect agree, and nothing steps afterwards. */
function assertNoJump(samples, what, { continuity = true } = {}) {
  const up = samples.upAt;
  assert.ok(up > 2, `${what}: the release was recorded (${up})`);
  // Continuity at the release: the first frame after it starts from where the lifted row was, not from its old slot.
  const beforeUp = samples.slice(0, up).filter(s => s.rect).at(-1);
  const afterUp = samples.slice(up).find(s => s.rect);
  const mid = r => ({ x: r.x + r.w / 2, y: r.y + r.h / 2 });
  const leap = Math.hypot(mid(afterUp.rect).x - mid(beforeUp.rect).x, mid(afterUp.rect).y - mid(beforeUp.rect).y);
  // The settle eases out of a standing start: cubic-bezier(.2,.8,.2,1) over 220 ms. How far it may have travelled by the first frame we see is
  // that curve's share of the whole flight at the time between the two frames (a frame that lands late under load has travelled further: a
  // 560 px flight is 59% done after 22 ms). The time since the last lifted frame is never less than the time since the release, so it is an upper bound.
  const elapsed = afterUp.t - beforeUp.t;
  const rest = samples.filter(s => s.rect).at(-1).rect;
  const flight = Math.hypot(mid(rest).x - mid(beforeUp.rect).x, mid(rest).y - mid(beforeUp.rect).y);
  const allowed = 12 + flight * (easeProgress(elapsed / 220) + 0.02);
  // (A tile that lands above the scrolled viewport flies a long way off screen: its continuity is not visible, so not asserted.)
  if (continuity) assert.ok(leap <= allowed, `${what}: the element leaps ${leap.toFixed(1)} px in ${elapsed.toFixed(0)} ms (a ${flight.toFixed(0)} px flight allows ${allowed.toFixed(0)}) between its last lifted frame and the first frame after the release`);
  const have = samples.filter(s => s.rect);
  if (process.env.DEBUG_JUMP) console.log(`  [${what}] release at frame ${up}; before: ${samples.slice(Math.max(0, up - 3), up).map(s => s.rect && s.rect.y.toFixed(1)).join(" ")}`);
  if (process.env.DEBUG_JUMP) console.log(`  [${what}]`, have.map(s => `${s.t.toFixed(0)}:${s.rect.x.toFixed(1)},${s.rect.y.toFixed(1)},${s.rect.w.toFixed(0)}x${s.rect.h.toFixed(0)}${s.running ? "*" : ""}@${s.scroll}`).join(" "));
  assert.ok(have.length > 5, `${what}: frames were sampled (${have.length})`);
  const final = have.at(-1).rect;
  const animated = have.map((s, i) => s.running > 0 ? i : -1).filter(i => i >= 0);
  const lastAnimating = animated.length ? have[animated.at(-1)] : have[0];
  const gap = r => Math.max(Math.abs(r.x - final.x), Math.abs(r.y - final.y), Math.abs(r.w - final.w), Math.abs(r.h - final.h));
  assert.ok(gap(lastAnimating.rect) <= 0.5, `${what}: the last animated frame is ${gap(lastAnimating.rect).toFixed(2)} px from the resting rect (jump)`);
  const after = have.slice(animated.length ? animated.at(-1) : 0);
  for (let i = 1; i < after.length; i++) assert.ok(Math.max(Math.abs(after[i].rect.x - after[i - 1].rect.x), Math.abs(after[i].rect.y - after[i - 1].rect.y)) <= 0.5, `${what}: steps ${(after[i].rect.y - after[i - 1].rect.y).toFixed(2)} px at ${after[i].t.toFixed(0)} ms after the animation ended`);
  // No frame may sit further from the resting rect than the lift allows, and the path must be continuous: no frame-to-frame leap bigger than the whole travel.
  return have;
}

/** For watchMoves and moveSteps. Per frame and row: the painted place, the slot under its transform, and the transform animations on it (with their first and last keyframe). */
const watchMoves = page => page.evaluate(() => {
  const seen = new WeakMap(); let count = 0;
  const ty = value => !value || value === "none" ? 0 : new DOMMatrixReadOnly(value).m42;
  const run = window.__w = { frames: [], py: 0 };
  window.addEventListener("pointermove", event => { run.py = event.clientY; }, true);
  // Two names (or a name and a label or the hint) on top of each other, unless an opaque lifted or landing row is what is on top.
  const clear = el => { for (let node = el; node && !node.matches(".contact-section"); node = node.parentElement) if (+getComputedStyle(node).opacity < .03) return true; return !el.getBoundingClientRect().height; };
  const alpha = colour => { const m = /rgba\(.*,\s*([\d.]+)\)|\/\s*([\d.]+)\)/.exec(colour); return m ? +(m[1] ?? m[2]) : colour === "transparent" ? 0 : 1; };
  const mixed = () => {
    const list = document.querySelector(".contact-section"), box = list.getBoundingClientRect();
    const texts = [...list.querySelectorAll(".tb-srow-main, .sidebar-eyebrow, .pin-frame-hint strong, .pin-frame-hint small")].filter(el => !clear(el)).map(el => {
      const r = el.getBoundingClientRect(), row = el.closest("[data-dnd-id]"), style = getComputedStyle(el);
      const solid = !!row && alpha(getComputedStyle(row).backgroundColor) > .99 && +getComputedStyle(row).opacity > .99;
      return { name: (row?.dataset.dndId ?? el.textContent).slice(0, 12), top: r.top + parseFloat(style.paddingTop), bottom: r.bottom - parseFloat(style.paddingBottom), over: solid && getComputedStyle(row).zIndex !== "auto" };
    }).filter(text => text.bottom > box.top && text.top < box.bottom).sort((x, y) => x.top - y.top);
    const bad = [];
    for (let i = 0; i < texts.length; i++) for (let j = i + 1; j < texts.length && texts[j].top < texts[i].bottom - 2; j++) if (!texts[i].over && !texts[j].over) bad.push(`${texts[i].name} and ${texts[j].name}`);
    return bad;
  };
  run.stop = window.__eachFrame(() => {
    const box = document.querySelector(".contact-section").getBoundingClientRect(), rows = {};
    for (const el of document.querySelectorAll(".contact-section [data-dnd-id]")) {
      const r = el.getBoundingClientRect();
      if (r.bottom < box.top || r.top > box.bottom) continue;
      const shift = ty(getComputedStyle(el).transform), centre = r.top + r.height / 2;
      const moves = el.getAnimations().filter(a => a.playState === "running" && a.effect.getKeyframes().some(k => "transform" in k)).map(a => {
        if (!seen.has(a)) seen.set(a, ++count);
        return { id: seen.get(a), from: ty(a.effect.getKeyframes()[0].transform), to: ty(a.effect.getKeyframes().at(-1).transform), css: a instanceof CSSTransition, t: Number(a.currentTime), d: Number(a.effect.getComputedTiming().duration) };
      });
      rows[el.dataset.dndId] = { y: centre, slot: centre - shift, shift, moves, held: el.hasAttribute("data-dnd-dragging") && !el.hasAttribute("data-dnd-settling") };
    }
    run.frames.push({ t: document.timeline.currentTime, py: run.py, rows, mixed: mixed() });
  });
});
// A step: an unanimated move, a layout shift under a running animation, or an animation that does not start where the row was.
// Where two moves meet on one row (a retarget, a glide added to a transition), the row may go no further in the frame than both carry it.
const moveSteps = frames => {
  const bad = [];
  for (let i = 1; i < frames.length; i++) for (const [id, now] of Object.entries(frames[i].rows)) {
    const before = frames[i - 1].rows[id];
    if (!before || now.held) continue;
    const fresh = now.moves.filter(move => !before.moves.some(old => old.id === move.id)), last = before.moves.at(-1);
    const step = fresh.length ? now.slot + fresh.at(-1).from - before.y : now.moves.length ? now.slot - before.slot : now.y - before.y;
    const moves = [...before.moves, ...fresh];
    // A retarget: the browser starts the new transition from where the old one is when the style changes, which is anywhere between the last
    // painted frame and this one. The curve says exactly where that is; nothing else is accepted.
    if (before.moves.length === 1 && fresh.length === 1 && now.moves.length === 1 && fresh[0].css && before.moves[0].css && Math.abs(now.slot - before.slot) < 1) {
      const old = before.moves[0], dt = frames[i].t - frames[i - 1].t;
      const value = t => old.from + (old.to - old.from) * easeProgress(t / old.d);
      const range = [value(old.t), value(old.t + dt)], start = fresh[0].from;
      if (start < Math.min(...range) - 2 || start > Math.max(...range) + 2) bad.push(`${id} retargets from ${start.toFixed(1)}, the old move was between ${range.map(v => v.toFixed(1))}, frame ${i}`);
      if (process.env.DEBUG_RETARGET) console.log(`  retarget ${id}: from ${start.toFixed(2)}; old move at ${range.map(v => v.toFixed(2)).join(" .. ")} (painted shift ${before.shift.toFixed(2)}, t ${old.t.toFixed(0)} + ${dt.toFixed(0)} of ${old.d})`);
      continue;
    }
    if (moves.length > 1) {
      const reach = moves.reduce((sum, move) => sum + Math.abs(move.to - move.from) * easeProgress((frames[i].t - frames[i - 1].t) / move.d), 2);
      if (Math.abs(now.y - before.y) > reach) bad.push(`${id} ${(now.y - before.y).toFixed(1)} px at frame ${i} of ${frames.length} (${reach.toFixed(1)} allowed)`);
      continue;
    }
    const ended = !now.moves.length && last && last.t + frames[i].t - frames[i - 1].t >= last.d - 1 && Math.abs(Math.abs(step) - Math.abs(before.shift)) < 2;
    if (Math.abs(step) > 2 && !ended) bad.push(`${id} ${step.toFixed(1)} px at frame ${i} of ${frames.length}`);
  }
  return bad;
};
const mixedNames = frames => [...new Set(frames.flatMap((frame, i) => frame.mixed.map(pair => `${pair} (frame ${i} of ${frames.length})`)))];

const results = [];
const failures = [];
const check = async (name, run) => {
  if (process.env.SIDEBAR_PINS_ONLY && !name.includes(process.env.SIDEBAR_PINS_ONLY)) return;
  try { await run(); results.push(name); console.log(`ok - ${name}`); }
  catch (error) { failures.push(name); console.log(`not ok - ${name}\n    ${String(error.message).split("\n").slice(0, 16).join("\n    ")}`); }
};

await check("dragging a row lifts it, but the list stays in recency order: nothing moves, nothing is saved", async () => {
  const { page, context, puts, errors } = await open();
  assert.deepEqual((await names(page)).slice(0, 4), ["Cat 00", "Cat 01", "Cat 02", "Cat 03"], "starts in recency order");
  const from = await centre(rowFor(page, "Cat 03"));
  // Lifting a row opens the pin zone above the list, which moves the rows down: aim at where Cat 00 is once the zone is open.
  await dragTo(page, from, { x: from.x, y: from.y - 20 }, { hold: true });
  await until(() => dropZoneVisible(page), "the drop zone");
  await sleep(300);
  const top = await centre(rowFor(page, "Cat 00"));
  await page.mouse.move(from.x, top.y - 12, { steps: 10 });
  // While held: the row is lifted (scale <= 1.02, shadow) and follows the pointer; the other rows keep their slots (rows are ordered by recency, a row only moves into the pinned dock).
  const lift = await page.evaluate(() => {
    const el = document.querySelector("[data-dnd-dragging]");
    const m = new DOMMatrixReadOnly(getComputedStyle(el).transform);
    return { scale: Math.hypot(m.a, m.b), shadow: getComputedStyle(el).boxShadow, label: el.querySelector(".contact-name").textContent };
  });
  assert.equal(lift.label, "Cat 03");
  assert.ok(lift.scale > 1.0 && lift.scale <= 1.0201, `lift scale ${lift.scale}`);
  assert.notEqual(lift.shadow, "none");
  await sleep(300);
  const moved = await page.evaluate(() => [...document.querySelectorAll(".conversation-row:not([data-dnd-dragging])")].slice(0, 4).map(el => new DOMMatrixReadOnly(getComputedStyle(el).transform).m42));
  assert.ok(moved.every(y => Math.abs(y) < 1.5), `rows do not glide aside for a drag inside the list: ${moved}`);
  // The held row is over the selected one, which keeps its fill (the rows around a drag do not light up, but it is not emptied either).
  const under = await page.evaluate(() => { const el = document.querySelector(".conversation-row.is-active"); return { hover: el.matches(":hover"), fill: getComputedStyle(el).backgroundColor }; });
  if (engine === "chromium") assert.ok(under.hover, "the pointer is over the selected row"); // WebKit may keep the old hover while a button is down
  assert.ok(!/rgba\(.*, 0\)|transparent/.test(under.fill), `the selected row keeps its fill under a drag (${under.fill})`);
  if (shots) await page.screenshot({ path: join(shots, "drag-reorder.png") });
  await page.mouse.up();
  await settled(page);
  assert.deepEqual((await names(page)).slice(0, 4), ["Cat 00", "Cat 01", "Cat 02", "Cat 03"], "the row went back to its recency slot");
  await sleep(300);
  assert.equal(puts.length, 0, "a drop that changes nothing saves nothing");
  await reload(page);
  await page.locator(".conversation-row").first().waitFor();
  assert.deepEqual((await names(page)).slice(0, 4), ["Cat 00", "Cat 01", "Cat 02", "Cat 03"], "recency order after a reload");
  assert.deepEqual(errors, []);
  await context.close();
});

await check("a click that does not drag still opens the chat, and a drag does not", async () => {
  const { page, context } = await open();
  await rowFor(page, "Cat 02").click();
  await page.waitForFunction(() => document.querySelector(".chat-name-pill h1")?.textContent === "Cat 02", null, { timeout: 5000 });
  const from = await centre(rowFor(page, "Cat 05"));
  await dragTo(page, from, { x: from.x, y: from.y - 130 });
  await settled(page);
  assert.equal(await page.locator(".chat-name-pill h1").innerText(), "Cat 02", "the drag did not open Cat 05");
  await context.close();
});

await check("the drop zone exists only while a row is dragged", async () => {
  const { page, context } = await open();
  assert.equal(await dropZoneVisible(page), false, "hidden at rest");
  const from = await centre(rowFor(page, "Cat 02"));
  await dragTo(page, from, { x: from.x, y: from.y + 60 }, { hold: true });
  assert.equal(await paneAttr(page, "data-dnd"), "row");
  await until(() => dropZoneVisible(page), "the drop zone to show");
  if (shots) await page.screenshot({ path: join(shots, "drop-zone-idle.png") });
  const zone = await centre(page.locator(".pin-frame"));
  await page.mouse.move(zone.x, zone.y, { steps: 8 });
  await until(async () => (await paneAttr(page, "data-dnd-over")) === "pin", "the zone to highlight");
  if (shots) await page.screenshot({ path: join(shots, "drop-zone-armed.png") });
  await page.mouse.move(from.x, from.y + 200, { steps: 8 });
  await until(async () => (await paneAttr(page, "data-dnd-over")) === "", "the highlight to clear");
  await page.keyboard.press("Escape");
  await settled(page);
  assert.equal(await dropZoneVisible(page), false, "hidden again after the drag ends");
  assert.deepEqual((await names(page)).slice(0, 3), ["Cat 00", "Cat 01", "Cat 02"], "Escape cancels the drag");
  await context.close();
});

await check("dropping on the zone pins: the row joins the pinned group with its cat and name, and leaves the list", async () => {
  const { page, context, puts } = await open();
  const from = await centre(rowFor(page, "Cat 02"));
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y - 30, { steps: 5 });
  await until(() => dropZoneVisible(page), "the drop zone");
  const zone = await centre(page.locator(".pin-frame"));
  await page.mouse.move(zone.x, zone.y, { steps: 10 });
  await page.mouse.up();
  await settled(page);
  await until(() => puts.length === 1, "the layout save");
  assert.deepEqual(puts[0].pinned, ["dm_02"]);
  assert.ok(!puts[0].order.includes("dm_02"), "a pinned conversation is not in the list order");
  assert.deepEqual(await pinnedNames(page), ["Cat 02"]);
  assert.ok(!(await names(page)).includes("Cat 02"), "no duplicate row");
  const tile = tileFor(page, "Cat 02");
  // V3 PR 5.1 (PageChat): a pinned place is a row of the same size under the Pinned eyebrow, not a large tile.
  const art = await tile.locator(".tb-botavatar").boundingBox();
  assert.ok(await tile.locator(".tb-botavatar svg").count() > 0, "the cat is drawn");
  assert.ok(Math.abs(art.height - (await rowFor(page, "Cat 00").locator(".tb-botavatar").boundingBox()).height) < 1, "the same avatar size as a list row");
  assert.equal(await page.locator(".pin-dock > .tb-eyebrow").count(), 1, "the pinned group has its eyebrow");
  assert.equal(await tile.getAttribute("aria-label"), "Cat 02");
  if (shots) await page.screenshot({ path: join(shots, "pinned-one.png") });
  await tile.click();
  await page.waitForFunction(() => document.querySelector(".chat-name-pill h1")?.textContent === "Cat 02", null, { timeout: 5000 });
  assert.ok((await tile.getAttribute("class")).includes("active"), "clicking a tile opens it and marks it current");
  await reload(page);
  await page.locator(".pin-tile").first().waitFor();
  assert.deepEqual(await pinnedNames(page), ["Cat 02"], "pins survive a reload");
  await context.close();
});

async function pinBy(page, name) {
  const from = await centre(rowFor(page, name));
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y - 30, { steps: 4 });
  await until(() => dropZoneVisible(page), "the drop zone");
  const zone = await centre(page.locator(".pin-frame"));
  await page.mouse.move(zone.x, zone.y, { steps: 8 });
  if (process.env.DEBUG_PIN) console.log("  [pinBy]", name, JSON.stringify(zone), await paneAttr(page, "data-dnd-over"), await page.evaluate(() => JSON.stringify(document.querySelector(".pin-dropzone").getBoundingClientRect())));
  await page.mouse.up();
  await settled(page);
}

await check("tiles reorder among themselves; dragging a tile back into the list unpins it at that spot", async () => {
  const { page, context, puts } = await open();
  await pinBy(page, "Cat 01");
  await pinBy(page, "Cat 04");
  await pinBy(page, "Cat 06");
  assert.deepEqual(await pinnedNames(page), ["Cat 01", "Cat 04", "Cat 06"]);
  const last = await centre(tileFor(page, "Cat 06"));
  const first = await centre(tileFor(page, "Cat 01"));
  await dragTo(page, last, { x: first.x - 20, y: first.y }, { hold: true });
  assert.equal(await paneAttr(page, "data-dnd"), "tile");
  assert.equal(await dropZoneVisible(page), false, "the pin zone is for rows, not tiles");
  await page.mouse.up();
  await settled(page);
  assert.deepEqual(await pinnedNames(page), ["Cat 06", "Cat 01", "Cat 04"]);
  await until(() => puts.at(-1)?.pinned.join() === "dm_06,dm_01,dm_04", "tile order saved");
  // Drag the middle tile down into the list between Cat 03 and Cat 05.
  const tile = await centre(tileFor(page, "Cat 01"));
  const between = await centre(rowFor(page, "Cat 03"));
  await dragTo(page, tile, { x: between.x, y: between.y + 24 }, { hold: true });
  if (shots) await page.screenshot({ path: join(shots, "tile-drag-out.png") });
  await page.mouse.up();
  await settled(page);
  assert.deepEqual(await pinnedNames(page), ["Cat 06", "Cat 04"]);
  // An unpinned conversation goes back to its recency slot, wherever it was dropped.
  assert.deepEqual((await names(page)).slice(0, 6), ["Cat 00", "Cat 01", "Cat 02", "Cat 03", "Cat 05", "Cat 07"], "Cat 01 is back at its recency slot");
  assert.deepEqual(puts.at(-1).pinned, ["dm_06", "dm_04"]);
  await context.close();
});

await check("the pinned area is the drop frame: below the search bar, around every tile, and nothing covers it at any scroll position", async () => {
  for (const pins of [0, 3]) for (const where of ["top", "middle", "bottom"]) {
    const { page, context } = await open();
    for (const name of ["Cat 01", "Cat 04", "Cat 06"].slice(0, pins)) await pinBy(page, name);
    await page.evaluate(w => { const el = document.querySelector(".contact-section"); el.scrollTop = w === "top" ? 0 : w === "middle" ? (el.scrollHeight - el.clientHeight) / 2 : el.scrollHeight; }, where);
    await sleep(250);
    const box = await page.locator(".contact-section").boundingBox();
    let pick = null;
    for (const n of await names(page)) { const b = await rowFor(page, n).boundingBox(); if (b && b.y > box.y + 10 && b.y + b.height < box.y + box.height - 10) { pick = n; break; } }
    assert.ok(pick, "a row is on screen");
    const from = await centre(rowFor(page, pick));
    await dragTo(page, from, { x: from.x, y: from.y + 8 }, { hold: true, steps: 4 });
    await until(() => dropZoneVisible(page), "the hint inside the frame");
    await sleep(500);
    // A scrolled list stays where it is when a row is lifted (the target may be a folder further down); the frame is at the top.
    if (where !== "top") {
      const held = await page.evaluate(() => { const r = document.querySelector("[data-dnd-dragging]").getBoundingClientRect(); return r.top + r.height / 2; });
      assert.ok(Math.abs(held - (from.y + 8)) <= 3, `${pins} pins, scrolled ${where}: the lifted row stays under the pointer (${held} vs ${from.y + 8})`);
      assert.ok(await page.evaluate(() => document.querySelector(".contact-section").scrollTop > 0), `${pins} pins, scrolled ${where}: the list does not jump to the top`);
      await page.evaluate(() => { document.querySelector(".contact-section").scrollTop = 0; });
      await sleep(200);
    }
    const probe = await page.evaluate(() => {
      const box = el => { const r = el.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, width: r.width, height: r.height }; };
      const frameEl = document.querySelector(".pin-frame");
      const frame = box(frameEl);
      const inside = el => frameEl.contains(el) || el.contains(frameEl);
      const hit = (a, b) => a.top < b.bottom - 0.5 && a.bottom > b.top + 0.5 && a.left < b.right - 0.5 && a.right > b.left + 0.5;
      const tiles = [...document.querySelectorAll(".pin-tile")].map(box);
      const regions = [["frame", frame], ...tiles.map((t, i) => ["tile " + i, t])];
      const offenders = [];
      // Anything in the sidebar that is painted over a region: elements inside the frame do not count; nothing outside it may overlap it.
      for (const el of document.querySelectorAll(".contact-pane *")) {
        if (inside(el) || el.hasAttribute("data-dnd-dragging") || el.closest("[data-dnd-dragging]")) continue;
        const cs = getComputedStyle(el);
        if (cs.display === "none" || cs.visibility === "hidden" || cs.opacity === "0") continue;
        const r = box(el);
        if (!r.width || !r.height) continue;
        for (const [name, region] of regions) if (hit(r, region)) offenders.push(`${el.className || el.tagName} over ${name}`);
      }
      // What is actually on top at points of the frame and at each tile's centre (this sees positioned layers and blurs, not only boxes).
      const topmost = [];
      const points = [[frame.left + frame.width / 2, frame.top + 6], [frame.left + 6, frame.top + frame.height / 2], [frame.right - 20, frame.bottom - 20], ...tiles.map(t => [t.left + t.width / 2, t.top + t.height / 2])];
      for (const [x, y] of points) { const hitEl = document.elementFromPoint(x, y); if (!hitEl || !frameEl.contains(hitEl)) topmost.push(`${hitEl?.className || hitEl?.tagName} at ${Math.round(x)},${Math.round(y)}`); }
      const search = box(document.querySelector(".sidebar-top"));
      const scroller = document.querySelector(".contact-section");
      const ghost = document.querySelector("[data-dnd-dragging]");
      const hint = box(document.querySelector(".pin-frame-hint"));
      return { frame, search, tiles, offenders, topmost, scrollTop: scroller.scrollTop, ghostZ: getComputedStyle(ghost).zIndex, frameZ: getComputedStyle(frameEl).zIndex, hint, hintDisplay: getComputedStyle(document.querySelector(".pin-frame-hint")).display, frameTouches: frame.height };
    });
    const what = `${pins} pins, scrolled ${where}`;
    assert.equal(probe.scrollTop, 0, `${what}: at the top of the list the whole frame is on screen`);
    assert.ok(probe.frame.top >= probe.search.bottom - 0.5, `${what}: the frame top ${probe.frame.top} is at or below the sidebar header bottom ${probe.search.bottom}`);
    assert.equal(probe.tiles.length, pins, `${what}: every pinned tile is drawn`);
    for (const [i, t] of probe.tiles.entries()) assert.ok(t.left >= probe.frame.left - 0.5 && t.right <= probe.frame.right + 0.5 && t.top >= probe.frame.top - 0.5 && t.bottom <= probe.frame.bottom + 0.5, `${what}: tile ${i} is inside the frame ${JSON.stringify(t)} vs ${JSON.stringify(probe.frame)}`);
    assert.ok(probe.hint.top >= probe.frame.top - 0.5 && probe.hint.bottom <= probe.frame.bottom + 0.5, `${what}: the hint is inside the frame`);
    if (pins === 0) assert.ok(probe.frame.height >= 100 && probe.frame.height <= 140, `${what}: the empty frame is about one tile row tall (${probe.frame.height})`);
    assert.deepEqual(probe.offenders, [], `${what}: nothing is laid over the frame or the tiles`);
    assert.deepEqual(probe.topmost, [], `${what}: the frame and the tiles are topmost`);
    assert.equal(probe.ghostZ, "110", `${what}: the ghost is on --z-drag`);
    assert.ok(probe.frameZ === "auto" || Number(probe.frameZ) < 110, `${what}: the frame is under the ghost`);
    if (shots) await page.screenshot({ path: join(shots, `frame-${pins}-pins-${where}.png`) });
    await page.keyboard.press("Escape");
    await settled(page);
    await context.close();
  }
});

await check("a drop lands where it ends: no step between the last animated frame and the resting rect (reorder, pin, unpin)", async () => {
  const { page, context } = await open();
  // Reorder inside the list.
  let from = await centre(rowFor(page, "Cat 04"));
  let top = await centre(rowFor(page, "Cat 01"));
  await dragTo(page, from, { x: from.x + 6, y: top.y - 4 }, { hold: true });
  await sleep(250);
  let frames = assertNoJump(await releaseSampled(page, "dm_04"), "reorder");
  assert.ok(frames.some(f => f.running > 0), "reorder: the settle animated");
  await settled(page);
  // Pin: the row becomes the large tile.
  from = await centre(rowFor(page, "Cat 03"));
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y - 30, { steps: 4 });
  await until(() => dropZoneVisible(page), "the drop zone");
  const zone = await centre(page.locator(".pin-frame"));
  await page.mouse.move(zone.x, zone.y, { steps: 8 });
  await sleep(250);
  frames = assertNoJump(await releaseSampled(page, "dm_03"), "pin");
  await settled(page);
  // Reorder inside the list again, now that a tile is above it.
  from = await centre(rowFor(page, "Cat 06"));
  top = await centre(rowFor(page, "Cat 02"));
  await dragTo(page, from, { x: from.x, y: top.y - 4 }, { hold: true });
  await sleep(250);
  assertNoJump(await releaseSampled(page, "dm_06"), "reorder under a tile");
  await settled(page);
  // Unpin by dragging the tile into the list.
  const tile = await centre(tileFor(page, "Cat 03"));
  const between = await centre(rowFor(page, "Cat 05"));
  await dragTo(page, tile, { x: between.x, y: between.y + 10 }, { hold: true });
  await sleep(250);
  assertNoJump(await releaseSampled(page, "dm_03"), "unpin");
  await context.close();
});

/** Samples every visible row per frame (as painted) around a release: place, opacity, scale, whether its cat is drawn, its running animations, and the pointer. */
const watchRows = async page => { await frameReader(page); await page.evaluate(() => {
  window.__rows = []; const at = { y: null };
  window.addEventListener("pointermove", event => { at.y = event.clientY; }, true);
  window.__rowsStop = window.__eachFrame(() => {
    const box = document.querySelector(".contact-section").getBoundingClientRect();
    window.__rows.push([...document.querySelectorAll(".contact-section [data-dnd-id]")].filter(el => { const r = el.getBoundingClientRect(); return r.bottom > box.top && r.top < box.bottom; }).map(el => {
      const s = getComputedStyle(el), m = new DOMMatrixReadOnly(s.transform === "none" ? undefined : s.transform), r = el.getBoundingClientRect();
      return { id: el.dataset.dndId, y: r.top, centre: r.top + r.height / 2, py: at.y, held: el.hasAttribute("data-dnd-dragging") && !el.hasAttribute("data-dnd-settling"), opacity: +s.opacity, scale: Math.hypot(m.a, m.b), cat: !el.querySelector(".tb-botavatar") || !!el.querySelector(".tb-botavatar svg, .tb-botavatar img"), animating: el.getAnimations().some(a => a.playState === "running") };
    }));
  });
}); };
const stopRows = page => page.evaluate(() => { window.__rowsStop(); return window.__rows; });
function assertNoFlash(frames, what) {
  assert.ok(frames.length > 10, `${what}: frames were sampled (${frames.length})`);
  const last = new Map();
  frames.forEach((rows, i) => rows.forEach(row => {
    assert.ok(row.cat, `${what}: frame ${i}: ${row.id} shows an empty avatar tile`);
    assert.ok(row.opacity > 0.99, `${what}: frame ${i}: ${row.id} fades (opacity ${row.opacity})`);
    assert.ok(row.scale > 0.99, `${what}: frame ${i}: ${row.id} shrinks (scale ${row.scale.toFixed(2)})`);
    const before = last.get(row.id);
    // The row in hand is under the pointer (it was pressed at its centre), in every frame.
    if (row.held && row.py !== null) { assert.ok(Math.abs(row.centre - row.py) <= 2, `${what}: frame ${i}: held ${row.id} is ${(row.centre - row.py).toFixed(1)} px off the pointer`); last.set(row.id, row); return; }
    // A row that is not animated holds still: a step of more than a few px between two frames is a jump.
    if (before && !before.held && !row.animating && !before.animating) assert.ok(Math.abs(row.y - before.y) <= 2, `${what}: frame ${i}: ${row.id} jumps ${(row.y - before.y).toFixed(1)} px with no animation`);
    last.set(row.id, row);
  }));
}

await check("a drop does not flash: rows keep their size, opacity and cat, and the rows that move glide (pin, unpin)", async () => {
  const { page, context } = await open();
  await pinBy(page, "Cat 05");
  await pinBy(page, "Cat 07");
  // Pin a row: it becomes a pinned row, a new element.
  const from = await centre(rowFor(page, "Cat 02"));
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y - 30, { steps: 4 });
  await until(() => dropZoneVisible(page), "the drop zone");
  const zone = await centre(page.locator(".pin-frame"));
  await page.mouse.move(zone.x, zone.y, { steps: 8 });
  await sleep(250);
  await watchRows(page); await sleep(80); await page.mouse.up(); await sleep(600);
  assertNoFlash(await stopRows(page), "pin");
  await settled(page);
  assert.deepEqual(await pinnedNames(page), ["Cat 05", "Cat 07", "Cat 02"]);
  // Unpin the first pinned row: it becomes a list row, and the pinned rows under it close the gap.
  const tile = await centre(tileFor(page, "Cat 05"));
  const below = await centre(rowFor(page, "Cat 04"));
  // Recorded from before the press: the pinned rows close the gap while the row is held outside the dock, so the drop itself moves none of them.
  await watchRows(page); await sleep(80);
  await dragTo(page, tile, { x: below.x, y: below.y + 10 }, { hold: true });
  await sleep(250);
  await page.mouse.up(); await sleep(600);
  const frames = await stopRows(page);
  assertNoFlash(frames, "unpin");
  assert.ok(frames.filter(rows => rows.some(row => row.id === "dm_05" && row.held)).length > 10, "unpin: the held row was sampled against the pointer");
  // The pinned row under the unpinned one glides up: it passes through places between its old and new slot.
  const ys = frames.map(rows => rows.find(row => row.id === "dm_07")?.y).filter(y => y !== undefined);
  const [start, end] = [ys[0], ys.at(-1)];
  assert.ok(start - end > 20, `unpin: the pinned row under the unpinned one moves up (${start} -> ${end})`);
  assert.ok(ys.some(y => y < start - 2 && y > end + 2), `unpin: the pinned row glides, not jumps (${ys.map(y => y.toFixed(0)).join(" ")})`);
  assert.deepEqual(await pinnedNames(page), ["Cat 07", "Cat 02"]);
  await context.close();
});

await check("a drop lands where it ends while the list is scrolled (reorder, then pin)", async () => {
  const { page, context } = await open();
  await page.evaluate(() => { document.querySelector(".contact-section").scrollTop = 400; });
  await sleep(200);
  const rows = await page.locator(".contact-section .conversation-row .contact-name").allInnerTexts();
  const box = await page.locator(".contact-section").boundingBox();
  const vis = [];
  for (const n of rows) { const b = await rowFor(page, n).boundingBox(); if (b && b.y > box.y + 20 && b.y + b.height < box.y + box.height - 20) vis.push(n); }
  const pick = vis[4], dest = vis[1];
  const from = await centre(rowFor(page, pick));
  const top = await centre(rowFor(page, dest));
  const id = "dm_" + pick.slice(4);
  await dragTo(page, from, { x: from.x + 6, y: top.y - 4 }, { hold: true });
  await sleep(250);
  assertNoJump(await releaseSampled(page, id), "scrolled reorder");
  await settled(page);
  // pin from a scrolled list: the lift takes the list to the top, so scroll down again and pick a row that is on screen
  await page.evaluate(() => { document.querySelector(".contact-section").scrollTop = 300; });
  await sleep(200);
  let target = null;
  for (const n of await names(page)) { const b = await rowFor(page, n).boundingBox(); if (b && b.y > box.y + 20 && b.y + b.height < box.y + box.height - 20) { target = n; break; } }
  const p2 = await centre(rowFor(page, target));
  await page.mouse.move(p2.x, p2.y); await page.mouse.down(); await page.mouse.move(p2.x, p2.y - 30, { steps: 4 });
  await until(() => dropZoneVisible(page), "zone");
  const z = await centre(page.locator(".pin-frame"));
  await page.mouse.move(z.x, z.y, { steps: 8 });
  await sleep(250);
  assertNoJump(await releaseSampled(page, "dm_" + target.slice(4)), "scrolled pin", { continuity: false });
  await context.close();
});

await check("a pickup does not jerk, and rows that stay are not rendered by a drag or a drop (reorder pinned, pin a row)", async () => {
  const { page, context } = await open();
  for (const name of ["Cat 01", "Cat 04", "Cat 06"]) await pinBy(page, name);
  const animationFrames = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  // Drag the last pinned row to the top. From the frame it is lifted, it is where the pointer carries it: no frame leaves it behind or ahead.
  const from = await centre(tileFor(page, "Cat 06"));
  const first = await centre(tileFor(page, "Cat 01"));
  await frameReader(page);
  await page.evaluate(({ y }) => {
    window.__pick = { frames: [], py: y };
    window.addEventListener("mousemove", event => { window.__pick.py = event.clientY; }, true);
    const el = () => document.querySelector('[data-dnd-id="dm_06"]');
    window.__pick.stop = window.__eachFrame(() => { const r = el()?.getBoundingClientRect(); if (r) window.__pick.frames.push({ cy: r.top + r.height / 2, h: r.height, py: window.__pick.py }); });
    window.__rowRenders.on = true;
  }, { y: from.y });
  await page.mouse.move(from.x, from.y);
  await animationFrames();
  await page.mouse.down();
  let y = from.y;
  for (let i = 0; i < 12; i++) { y -= 2; await page.mouse.move(from.x, y); await animationFrames(); }
  for (let i = 1; i <= 20; i++) { await page.mouse.move(from.x, y + (first.y - 4 - y) * i / 20); await animationFrames(); }
  await sleep(250);
  const pick = await page.evaluate(() => { window.__pick.stop(); return window.__pick.frames; });
  const base = pick[0];
  const lifted = pick.findIndex(f => f.h / base.h > 1.01);
  assert.ok(lifted > 0, "the row was lifted");
  const offsets = pick.slice(lifted).map(f => (f.cy - base.cy) - (f.py - pick[0].py));
  assert.ok(offsets.every(offset => Math.abs(offset) <= 2), `from the frame it is lifted the row is under the pointer (offsets ${offsets.map(o => o.toFixed(1)).join(" ")})`);
  // The drop: no step either (the helpers read the settle frame by frame).
  assertNoJump(await releaseSampled(page, "dm_06"), "pinned reorder");
  await settled(page);
  assert.deepEqual(await pinnedNames(page), ["Cat 06", "Cat 01", "Cat 04"]);
  // Only the pinned rows (the one that moved and the ones that made room) may render; a plain list row never does.
  const listRows = ids => ids.filter(id => !["dm_01", "dm_04", "dm_06"].includes(id));
  const reordered = await page.evaluate(() => Object.keys(window.__rowRenders.ids));
  assert.deepEqual(listRows(reordered), [], `list rows rendered during a pinned reorder: ${listRows(reordered)}`);
  // Pin a list row: the others in the list stay as they are.
  await page.evaluate(() => { window.__rowRenders.ids = {}; });
  const row = await centre(rowFor(page, "Cat 03"));
  await page.mouse.move(row.x, row.y);
  await page.mouse.down();
  await page.mouse.move(row.x, row.y - 30, { steps: 4 });
  await until(() => dropZoneVisible(page), "the drop zone");
  const zone = await centre(page.locator(".pin-frame"));
  await page.mouse.move(zone.x, zone.y, { steps: 8 });
  await sleep(250);
  await page.mouse.up();
  await settled(page);
  assert.ok((await pinnedNames(page)).includes("Cat 03"), "Cat 03 is pinned");
  const pinned = await page.evaluate(() => Object.keys(window.__rowRenders.ids));
  assert.deepEqual(listRows(pinned).filter(id => id !== "dm_03"), [], `list rows rendered while pinning: ${listRows(pinned).filter(id => id !== "dm_03")}`);
  await context.close();
});

await check("a refresh in the middle of a drag or a drop moves nothing: the row stays under the pointer, the rows glide once", async () => {
  const seed = structuredClone(baseConvs);
  const { page, context } = await open({ dms: seed });
  for (const name of ["Cat 01", "Cat 04", "Cat 06"]) await pinBy(page, name);
  await frameReader(page);
  // Each refresh brings another row's newest message, so the workspace does render (one with nothing new is dropped).
  let note = 0;
  const refresh = () => { seed.find(c => c.id === "dm_09").last_message.content = `Synthetic note ${++note}`; return page.evaluate(() => { window.dispatchEvent(new Event("focus")); }); };
  for (const [what, pick, target] of [["list row", () => rowFor(page, "Cat 03"), () => rowFor(page, "Cat 05")], ["pin", () => rowFor(page, "Cat 03"), () => page.locator(".pin-frame")], ["reorder", () => tileFor(page, "Cat 03"), () => tileFor(page, "Cat 01")], ["unpin", () => tileFor(page, "Cat 04"), () => rowFor(page, "Cat 05")]]) {
    const from = await centre(pick()), id = await pick().getAttribute("data-dnd-id");
    await page.mouse.move(from.x, from.y);
    await watchMoves(page);
    await page.mouse.down();
    for (let i = 1; i <= 6; i++) { await page.mouse.move(from.x, from.y + i * 2); await sleep(16); if (i === 4) await refresh(); }
    const to = await centre(target());
    for (let i = 1; i <= 14; i++) { await page.mouse.move(from.x, from.y + 12 + (to.y - from.y - 12) * i / 14); await sleep(16); }
    await sleep(250);
    await refresh();
    await sleep(120);
    await page.mouse.up();
    for (let i = 0; i < 3; i++) { await sleep(50); await refresh(); }
    await settled(page);
    await refresh();
    await sleep(400);
    const frames = await page.evaluate(() => { window.__w.stop(); return window.__w.frames; });
    const off = frames.filter(frame => frame.rows[id]?.held).map(frame => Math.abs(frame.rows[id].y - frame.py));
    assert.ok(off.length > 5, `${what}: the row was lifted`);
    assert.ok(Math.max(...off) <= 2, `${what}: the held row is under the pointer in every frame (${Math.max(...off).toFixed(1)} px off)`);
    assert.deepEqual(moveSteps(frames), [], `${what}: no row steps`);
    assert.deepEqual(mixedNames(frames), [], `${what}: no name is drawn through another, a label or the hint`);
  }
  // A scroll is not a move: the next render plays nothing.
  await page.evaluate(() => { document.querySelector(".contact-section").scrollTop = 400; });
  await sleep(100);
  await watchMoves(page);
  await refresh();
  await sleep(500);
  const still = await page.evaluate(() => { window.__w.stop(); return window.__w.frames; });
  assert.ok(still.length > 5, "frames were sampled after the scroll");
  assert.deepEqual(still.flatMap(frame => Object.values(frame.rows).flatMap(row => row.moves)), [], "a render after a scroll animates no row");
  await context.close();
});

await check("a row that changes while it is held, or while it makes room, keeps the drag: unread, and a new order", async () => {
  const seed = structuredClone(baseConvs);
  const { page, context } = await open({ dms: seed });
  for (const name of ["Cat 01", "Cat 04", "Cat 06"]) await pinBy(page, name);
  await frameReader(page);
  const refresh = async (id, change) => { Object.assign(seed.find(c => c.id === id), change); await page.evaluate(() => { window.dispatchEvent(new Event("focus")); }); };
  const unread = (page, id) => page.waitForFunction(x => document.querySelector(`[data-dnd-id="${x}"]`)?.classList.contains("is-unread"), id, { timeout: 4000 });
  const lifted = () => page.evaluate(() => { const el = document.querySelector("[data-dnd-dragging]"); if (!el) return null; const s = getComputedStyle(el); return { id: el.dataset.dndId, z: s.zIndex, shadow: s.boxShadow !== "none", pointer: s.pointerEvents }; });
  // 1. The held row turns unread; then it moves up the list, as it does when the message is new.
  const from = await centre(rowFor(page, "Cat 05"));
  await page.mouse.move(from.x, from.y);
  await watchMoves(page);
  await page.mouse.down();
  for (let i = 1; i <= 8; i++) { await page.mouse.move(from.x, from.y + i * 2); await sleep(16); }
  await refresh("dm_05", { unread_count: 2, last_message: { ...seed.find(c => c.id === "dm_05").last_message, seq: 2 } });
  await unread(page, "dm_05");
  assert.deepEqual(await lifted(), { id: "dm_05", z: "110", shadow: true, pointer: "none" }, "the row is still lifted after it turned unread");
  await refresh("dm_05", { updated_at: iso(5000), last_message: { id: "m_new", seq: 3, role: "assistant", content: "New", created_at: iso(5000) } });
  await until(async () => (await names(page))[0] === "Cat 05", "the new order");
  await sleep(300);
  assert.deepEqual(await lifted(), { id: "dm_05", z: "110", shadow: true, pointer: "none" }, "and after the list took a new order");
  for (let i = 8; i <= 14; i++) { await page.mouse.move(from.x, from.y + i * 2); await sleep(16); }
  let frames = await page.evaluate(() => { window.__w.stop(); return window.__w.frames; });
  const off = frames.filter(frame => frame.rows.dm_05?.held).map(frame => Math.abs(frame.rows.dm_05.y - frame.py));
  assert.ok(off.length > 10 && Math.max(...off) <= 2, `the held row stays under the pointer (${Math.max(...off).toFixed(1)} px off)`);
  assert.deepEqual(moveSteps(frames), [], "no other row steps");
  await page.mouse.up();
  await settled(page);
  // 2. A neighbour turns unread while it makes room: its move goes on.
  const tile = await centre(tileFor(page, "Cat 06")), first = await centre(tileFor(page, "Cat 01"));
  await page.mouse.move(tile.x, tile.y);
  await page.mouse.down();
  for (let i = 1; i <= 3; i++) { await page.mouse.move(tile.x, tile.y - i * 3); await sleep(16); }
  await watchMoves(page);
  await page.mouse.move(tile.x, first.y);
  await refresh("dm_01", { unread_count: 1, last_message: { ...seed.find(c => c.id === "dm_01").last_message, seq: 2 } });
  await unread(page, "dm_01");
  await sleep(300);
  frames = await page.evaluate(() => { window.__w.stop(); return window.__w.frames; });
  assert.deepEqual(moveSteps(frames), [], "the neighbour glides on");
  const room = await page.evaluate(() => { const el = document.querySelector('[data-dnd-id="dm_01"]'); return { live: el.hasAttribute("data-dnd-live"), y: new DOMMatrixReadOnly(getComputedStyle(el).transform).m42 }; });
  assert.ok(room.live && Math.abs(room.y - 52) <= 1, `the neighbour has made room (${JSON.stringify(room)})`);
  await page.mouse.up();
  await settled(page);
  assert.deepEqual(await pinnedNames(page), ["Cat 06", "Cat 01", "Cat 04"]);
  await context.close();
});

await check("lifting a row in a scrolled list shows the top of the list at once: nothing flies, no names cross, the row stays under the pointer", async () => {
  const { page, context } = await open();
  for (const name of ["Cat 01", "Cat 04", "Cat 06"]) await pinBy(page, name);
  await frameReader(page);
  await page.evaluate(() => { document.querySelector(".contact-section").scrollTop = 400; });
  await sleep(200);
  const id = await page.evaluate(() => { const box = document.querySelector(".contact-section").getBoundingClientRect(); return [...document.querySelectorAll(".conversation-row")].find(row => row.getBoundingClientRect().top > box.top + 260).dataset.dndId; });
  const from = await centre(page.locator(`[data-dnd-id="${id}"]`));
  await page.mouse.move(from.x, from.y);
  await watchMoves(page);
  await page.mouse.down();
  for (let i = 1; i <= 20; i++) { await page.mouse.move(from.x, from.y + i * 2); await sleep(16); }
  const frames = await page.evaluate(() => { window.__w.stop(); return window.__w.frames; });
  const held = frames.filter(frame => frame.rows[id]?.held);
  assert.ok(held.length > 10, "the row was lifted");
  const off = Math.max(...held.map(frame => Math.abs(frame.rows[id].y - frame.py)));
  assert.ok(off <= 2, `the row stays under the pointer (${off.toFixed(1)} px off)`);
  assert.deepEqual(held.flatMap(frame => Object.entries(frame.rows).filter(([row, at]) => row !== id && at.moves.length).map(([row]) => row)), [], "no row flies to its new place");
  assert.deepEqual(mixedNames(frames), [], "no names cross");
  await page.keyboard.press("Escape");
  await settled(page);
  await context.close();
});

await check("the context menu pins and unpins, for rows and tiles", async () => {
  const { page, context, puts } = await open();
  await rowFor(page, "Cat 03").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Pin", exact: true }).click();
  await until(() => puts.length === 1, "save");
  assert.deepEqual(await pinnedNames(page), ["Cat 03"]);
  assert.deepEqual(puts[0].pinned, ["dm_03"]);
  await tileFor(page, "Cat 03").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Unpin", exact: true }).click();
  await until(() => puts.length === 2, "save");
  assert.deepEqual(await pinnedNames(page), []);
  assert.deepEqual((await names(page)).slice(0, 5), ["Cat 00", "Cat 01", "Cat 02", "Cat 03", "Cat 04"], "an unpinned conversation returns at its recency slot");
  await context.close();
});

await check("a pinned group shows the group initials, not a cat", async () => {
  const { page, context } = await open();
  await rowFor(page, "Synthetic Group").scrollIntoViewIfNeeded();
  await rowFor(page, "Synthetic Group").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Pin", exact: true }).click();
  await page.locator(".pin-tile .tb-avatar").waitFor();
  assert.deepEqual(await pinnedNames(page), ["Synthetic Group"]);
  // A group is an initials disc in the kit Avatar (V3 PR 5.1, PageChat); no cat is drawn for it.
  assert.equal(await page.locator(".pin-tile .tb-avatar").innerText(), "SG", "the group draws its initials");
  assert.equal(await page.locator(".pin-tile .tofi-avatar").count(), 0, "no cat for a group");
  await context.close();
});

await check("keyboard: Alt+Arrow moves a tile and focus stays, the move is announced; rows follow recency and do not move", async () => {
  const { page, context, puts } = await open();
  // Rows are ordered by recency: Alt+Arrow does nothing on them and saves nothing.
  await rowFor(page, "Cat 01").focus();
  await page.keyboard.press("Alt+ArrowDown");
  await sleep(300);
  assert.deepEqual((await names(page)).slice(0, 3), ["Cat 00", "Cat 01", "Cat 02"]);
  assert.equal(puts.length, 0);
  await page.keyboard.press("Alt+ArrowUp");
  await sleep(200);
  assert.equal(puts.length, 0);
  // Pin from the keyboard through the menu, then move the tile.
  await rowFor(page, "Cat 05").focus();
  await page.keyboard.press("Shift+F10");
  await page.getByRole("menuitem", { name: "Pin", exact: true }).waitFor();
  assert.equal(await page.evaluate(() => document.activeElement?.textContent), "Pin", "the menu takes focus");
  await page.keyboard.press("Enter");
  await until(() => puts.length === 1, "pin saved");
  await rowFor(page, "Cat 06").focus();
  await page.keyboard.press("Shift+F10");
  await page.keyboard.press("Enter");
  await until(() => puts.length === 2, "second pin saved");
  assert.deepEqual(await pinnedNames(page), ["Cat 05", "Cat 06"]);
  await tileFor(page, "Cat 06").focus();
  await page.keyboard.press("Alt+ArrowLeft");
  await until(() => puts.length === 3, "tile move saved");
  assert.deepEqual(await pinnedNames(page), ["Cat 06", "Cat 05"]);
  assert.equal(await page.evaluate(() => document.activeElement?.querySelector(".contact-name")?.textContent), "Cat 06");
  assert.match(await live(page), /Cat 06 moved to position 1 of 2/);
  await context.close();
});

await check("announcements: lift, pin and unpin are spoken", async () => {
  const { page, context, puts } = await open();
  const from = await centre(rowFor(page, "Cat 04"));
  await dragTo(page, from, { x: from.x, y: from.y }, { hold: true, steps: 1 });
  await page.mouse.move(from.x, from.y + 10);
  await until(async () => /Picked up Cat 04\. Position 5 of /.test(await live(page)), "pickup announcement");
  await page.mouse.move(from.x, from.y - 140, { steps: 10 });
  await page.mouse.up();
  await settled(page);
  assert.equal(puts.length, 0, "a row dropped back in the list changes nothing");
  await pinBy(page, "Cat 07");
  await until(async () => /Cat 07 pinned\. Position 1 of 1/.test(await live(page)), "pin announcement");
  assert.equal(puts.length, 1);
  // A tile dragged back into the list is spoken as an unpin.
  const tile = await centre(tileFor(page, "Cat 07"));
  const rowAt = await centre(rowFor(page, "Cat 05"));
  await dragTo(page, tile, { x: rowAt.x, y: rowAt.y + 10 });
  await settled(page);
  await until(async () => /Cat 07 unpinned\. Position \d+ of /.test(await live(page)), "unpin announcement");
  await context.close();
});

await check("a pressed pinned row takes the kit press fill and does not move, with or without reduced motion", async () => {
  for (const reduced of [false, true]) {
    const { page, context } = await open({ reduced });
    await rowFor(page, "Cat 02").click({ button: "right" });
    await page.getByRole("menuitem", { name: "Pin", exact: true }).click();
    const tile = tileFor(page, "Cat 02");
    await tile.waitFor();
    await page.mouse.move(0, 0);
    await settled(page);
    const at = await centre(tile);
    const rest = await tile.evaluate(node => ({ transform: getComputedStyle(node).transform, background: getComputedStyle(node).backgroundColor }));
    await page.mouse.move(at.x, at.y);
    await page.mouse.down();
    await sleep(250);
    const down = await tile.evaluate(node => ({ transform: getComputedStyle(node).transform, background: getComputedStyle(node).backgroundColor, shadow: getComputedStyle(node).boxShadow }));
    if (shots) await page.screenshot({ path: join(shots, reduced ? "dock-press-reduced.png" : "dock-press.png"), clip: { x: Math.max(0, at.x - 90), y: Math.max(0, at.y - 80), width: 180, height: 160 } });
    await page.mouse.up();
    assert.notEqual(down.background, rest.background, "the pressed tile changes its surface");
    assert.equal(down.shadow, "none", "no shadow on a pressed row");
    // The V2 push (translate and scale) is gone: the kit row only takes its pressed fill.
    assert.ok(down.transform === "none" || down.transform === rest.transform, `no movement (${down.transform})`);
    await context.close();
  }
});

await check("reduced motion: neighbours do not glide, but the row still follows the pointer", async () => {
  for (const reduced of [false, true]) {
    const { page, context } = await open({ reduced });
    const from = await centre(rowFor(page, "Cat 03"));
    await dragTo(page, from, { x: from.x, y: from.y - 100 }, { hold: true });
    const probe = await page.evaluate(() => {
      const other = document.querySelector(".conversation-row:not([data-dnd-dragging])");
      const drag = document.querySelector("[data-dnd-dragging]");
      return { neighbour: getComputedStyle(other).transitionDuration, dragged: new DOMMatrixReadOnly(getComputedStyle(drag).transform).m42 };
    });
    const longest = Math.max(...probe.neighbour.split(",").map(part => parseFloat(part) * (part.includes("ms") ? 1 : 1000)));
    if (reduced) assert.ok(longest <= 1, `no glide under reduced motion (${probe.neighbour})`);
    else assert.ok(longest >= 100, `neighbours glide (${probe.neighbour})`);
    assert.ok(probe.dragged < -50, "the dragged row follows the pointer either way");
    await page.mouse.up();
    // The drop settles the row with a glide, unless motion is reduced: then it lands at once. Reduced motion still runs
    // every CSS transition for 0.01 ms (forced.css switch-off); whether one is caught in this frame is timing,
    // so only motion longer than 1 ms counts as a glide.
    const gliding = await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => resolve(document.getAnimations().filter(a => a.effect?.target?.matches?.("[data-dnd-id]") && Number(a.effect.getComputedTiming().duration) > 1).length))));
    if (reduced) assert.equal(gliding, 0, "no settle animation under reduced motion");
    else assert.ok(gliding >= 1, "the dropped row glides into place");
    await settled(page);
    await context.close();
  }
});

// Cost of a drag over 61 conversations, at 1x and 4x CPU. Each rate runs the drag on three fresh pages and the median run is judged.
// Enforced, per rate: script per frame within 0.75 ms x rate of the idle page's, layouts per frame within 1.5 of idle (both CPU time,
// so a busy machine does not move them). Pickup stall, steady worst frame and p95 are measured and printed, not asserted.
const PICKUP_FRAMES = 18;
async function timedDrag(rate) {
  const { page, context } = await open({ viewport: { width: 1180, height: 760 } });
  const cdp = await context.newCDPSession(page);
  await cdp.send("Performance.enable");
  if (rate > 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate });
  const metrics = async () => Object.fromEntries((await cdp.send("Performance.getMetrics")).metrics.map(m => [m.name, m.value]));
  await page.evaluate(() => {
    window.__frames = [];
    window.__long = 0;
    try { new PerformanceObserver(list => { window.__long += list.getEntries().length; }).observe({ entryTypes: ["longtask"] }); } catch {}
    let last = performance.now();
    const tick = now => { window.__frames.push(now - last); last = now; requestAnimationFrame(tick); };
    requestAnimationFrame(tick);
  });
  await sleep(600);
  await page.evaluate(() => { window.__frames.length = 0; window.__long = 0; });
  // Idle baseline: the page's own cost per frame with nothing dragged (the avatars breathe, so it is not zero).
  const idle0 = await metrics();
  await sleep(700);
  const idle1 = await metrics();
  const idleFrames = await page.evaluate(() => window.__frames.length);
  const idleLayouts = (idle1.LayoutCount - idle0.LayoutCount) / idleFrames;
  const idleScript = (idle1.ScriptDuration - idle0.ScriptDuration) * 1000 / idleFrames;
  await page.evaluate(() => { window.__frames.length = 0; window.__long = 0; });
  const before = await metrics();
  const from = await centre(rowFor(page, "Cat 02"));
  const pane = await page.locator(".contact-section").boundingBox();
  // Down through the visible rows and into the bottom auto-scroll band, then back up past the top: both scroll directions.
  await page.mouse.move(from.x, from.y);
  const start = await page.evaluate(() => window.__frames.length);
  await page.mouse.down();
  for (let i = 1; i <= 90; i++) { await page.mouse.move(from.x, from.y + (pane.y + pane.height - 6 - from.y) * i / 90); await sleep(8); }
  await sleep(500);
  for (let i = 1; i <= 90; i++) { await page.mouse.move(from.x, pane.y + pane.height - 6 - (pane.height - 70) * i / 90); await sleep(8); }
  const after = await metrics();
  const frames = await page.evaluate(() => window.__frames.slice());
  const long = await page.evaluate(() => window.__long);
  await page.mouse.up();
  await settled(page);
  await context.close();
  const n = ms => Math.round(ms / (1000 / 60));
  const pickup = frames.slice(start, start + PICKUP_FRAMES), steady = frames.slice(start + PICKUP_FRAMES);
  const sorted = [...frames].sort((a, b) => a - b);
  return {
    frames: frames.length, long, idleScript, idleLayouts,
    pickupStall: pickup.reduce((sum, ms) => sum + Math.max(0, n(ms) - 1), 0),
    steadyWorst: Math.max(...steady.map(n)),
    p95: sorted[Math.floor(sorted.length * 0.95)],
    dropped: sorted.filter(ms => ms > 34).length,
    scriptDelta: (after.ScriptDuration - before.ScriptDuration) * 1000 / frames.length - idleScript,
    layoutsDelta: (after.LayoutCount - before.LayoutCount) / frames.length - idleLayouts,
  };
}

for (const rate of engine === "chromium" ? [1, 4] : []) await check(`frame timing: a drag across 60 conversations keeps animation frames on budget (${rate}x CPU, median of 3 runs)`, async () => {
  const runs = [];
  for (let i = 0; i < 3; i++) {
    const run = await timedDrag(rate);
    runs.push(run);
    console.log(`  ${rate}x run ${i + 1}: ${run.frames} frames, pickup stall ${run.pickupStall}, steady worst ${run.steadyWorst} frames, p95 ${run.p95.toFixed(1)} ms, ${run.long} long tasks, script +${run.scriptDelta.toFixed(2)} ms/frame over idle ${run.idleScript.toFixed(2)}, layouts +${run.layoutsDelta.toFixed(2)}/frame`);
  }
  // The median run: the one in the middle by script cost per frame.
  const median = [...runs].sort((a, b) => a.scriptDelta - b.scriptDelta)[1];
  assert.ok(median.frames > 20, "enough frames were observed");
  // Frame intervals (stalls, p95, dropped frames, long tasks) are printed above for a person to read but not asserted: they read the
  // wall clock, so they fail when anything else runs on the machine (main and a quiet laptop disagreed; 2026-11-26, owner rule on flaky
  // tests). What stays is CPU time, which a busy machine does not change: script and layouts per frame over the idle page's.
  // 0.75 ms per frame per CPU step over idle is the limit set for dnd-kit (2026-11-19); the engine is held to the same one.
  assert.ok(median.scriptDelta <= 0.75 * rate, `a drag adds ${median.scriptDelta.toFixed(2)} ms of script per frame to the idle ${median.idleScript.toFixed(2)}`);
  assert.ok(median.layoutsDelta <= 1.5, `a drag adds at most a layout or so per frame to the idle ${median.idleLayouts.toFixed(2)} (got +${median.layoutsDelta.toFixed(2)})`);
});

// ---- touch at phone width
async function touch(cdp, type, x, y) {
  await cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y, id: 1 }] });
}

for (const _ of engine === "chromium" ? [0] : []) await check("touch: a long press drags a row at 390 px; a quick swipe scrolls; a tap still pushes into the chat", async () => {
  const { page, context, puts } = await open({ viewport: { width: 390, height: 844 }, touch: true });
  const cdp = await context.newCDPSession(page);
  // A swipe that starts moving before the press delay is a scroll, not a drag.
  let p = await centre(rowFor(page, "Cat 03"));
  await touch(cdp, "touchStart", p.x, p.y);
  for (let i = 1; i <= 6; i++) { await touch(cdp, "touchMove", p.x, p.y - i * 12); await sleep(16); }
  await touch(cdp, "touchEnd");
  await sleep(500);
  assert.equal(puts.length, 0);
  assert.equal(await page.locator("[data-dnd-dragging]").count(), 0);
  if (process.env.DEBUG_TOUCH) await page.evaluate(() => { window.__ev = []; for (const t of ["pointerdown","pointermove","pointerup","pointercancel","touchmove","contextmenu","click","touchstart","touchend"]) window.addEventListener(t, e => window.__ev.push(t + (e.cancelable === false ? "!" : "")), true); });
  // Long press, then drag Cat 03 to the top: it lifts, but a row does not take a new place in the list.
  await page.evaluate(() => document.querySelector(".contact-section").scrollTo(0, 0));
  p = await centre(rowFor(page, "Cat 03"));
  await touch(cdp, "touchStart", p.x, p.y);
  await sleep(520);
  await until(async () => (await page.locator("[data-dnd-dragging]").count()) === 1, "the long press to lift the row");
  await sleep(300);
  const top = await centre(rowFor(page, "Cat 00")); // the pin zone opened above the list: Cat 00 is lower than before the lift
  if (shots) await page.screenshot({ path: join(shots, "touch-lifted-390.png") });
  for (let i = 1; i <= 12; i++) { await touch(cdp, "touchMove", p.x, p.y + (top.y - 14 - p.y) * i / 12); await sleep(16); }
  await touch(cdp, "touchEnd");
  if (process.env.DEBUG_TOUCH) console.log((await page.evaluate(() => window.__ev)).join(" "));
  await settled(page);
  assert.deepEqual((await names(page)).slice(0, 4), ["Cat 00", "Cat 01", "Cat 02", "Cat 03"]);
  assert.equal(puts.length, 0, "nothing is saved for a drop that changes nothing");
  // The page did not open the chat from the drag.
  assert.ok(await page.locator(".contact-pane.open").count() > 0, "still on the list");
  // A long press released without moving opens the menu rather than leaving the row lifted.
  p = await centre(rowFor(page, "Cat 05"));
  await touch(cdp, "touchStart", p.x, p.y);
  await sleep(520);
  await touch(cdp, "touchEnd");
  if (process.env.DEBUG_TOUCH) { await sleep(300); console.log("menu", await page.locator(".sidebar-context-menu").count(), await page.evaluate(() => window.__ev.slice(-12).join(" "))); }
  await page.getByRole("menuitem", { name: "Pin", exact: true }).waitFor({ timeout: 4000 });
  await until(async () => (await page.locator("[data-dnd-dragging]").count()) === 0, "the lifted row to settle back");
  await sleep(450); // the release's own click is ignored for a moment so it cannot hit the menu that just opened under the finger
  await page.getByRole("menuitem", { name: "Pin", exact: true }).tap();
  await until(() => puts.length === 1, "pin saved");
  await page.locator(".pin-tile").first().waitFor();
  await sleep(600);
  if (shots) await page.screenshot({ path: join(shots, "pinned-390.png") });
  // Taps still push the chat in over the list, for a tile and for a row.
  await page.locator(".pin-tile").first().tap();
  await page.waitForFunction(() => document.querySelector(".chat-name-pill h1")?.textContent === "Cat 05", null, { timeout: 5000 });
  await until(async () => (await page.locator(".contact-pane.open").count()) === 0, "the list to slide away");
  await context.close();
});

await browser.close();
await server.close();
await rm(outDir, { recursive: true, force: true });
if (failures.length) { console.log(`sidebar pins checks: FAIL (${failures.length} of ${failures.length + results.length}): ${failures.join("; ")}`); process.exit(1); }
console.log(`sidebar pins checks: PASS (${results.length} scenarios)`);
