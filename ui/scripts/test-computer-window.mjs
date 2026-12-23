// Computer window: small floating screen -> big dialog, a stable 16:10 frame while loading, and its failure state.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> npm run test:computer-window
// Synthetic only: a Vite dev server for the real App and Playwright stubs for every /api/* call.
import assert from "node:assert/strict";
import {exerciseBrowserEntry} from "./test-bot-browser-pip.mjs";
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { installStubs, launch, startUi, ui } from "./computer-window-fixture.mjs";

const output = resolve(ui, "../artifacts/computer-window");
mkdirSync(output, { recursive: true });
const TARGET = 1.6;
const { server, origin } = await startUi();
const browser = await launch();
const results = [];
const info = (state, extra = {}) => ({ kind: "firecracker", state, ...extra });

// The lease says who is working. The run and its observed tool call say which
// surface can open. Keep the lease independent so it can arrive after the call.
function computerWork(id, mode = "desktop") {
  const now = Date.now();
  const iso = ms => new Date(now - ms).toISOString();
  const scope = { bot_id: "bot-synthetic", conversation_id: "conv-synthetic" };
  const message = { id: `msg-${id}`, seq: 1, conversation_id: scope.conversation_id, role: "user", content: "Check the screen.", created_at: iso(9000), run_id: id };
  const run = { ...scope, id, origin_conversation_id: scope.conversation_id, queue_seq: 1, model: "synthetic-model", status: "running", trigger_message_id: message.id, created_at: iso(8000), updated_at: iso(0) };
  const activity = { ...scope, run_id: id, call_id: `call-${id}`, name: `computer_${mode}`,
    arguments: JSON.stringify({ action: mode === "browser" ? "browser.snapshot" : "desktop.capture" }),
    result: "", status: "running", truncated: false, started_at: iso(4000), updated_at: iso(0) };
  return { messages: [message], run, activity, lease: { owner: { ...scope, run_id: id, kind: "bot" }, waiting: [] }, ownership: { owner: null, waiting: [] } };
}

async function open({ width = 1440, height = 900, theme = "light", reducedMotion = false, state }) {
  const context = await browser.newContext({ viewport: { width, height }, reducedMotion: reducedMotion ? "reduce" : "no-preference", colorScheme: theme });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await context.addInitScript(() => {
    // Records every Element.animate() on the computer screen: the FLIP is the only one the window makes.
    window.__flips = [];
    const animate = Element.prototype.animate;
    Element.prototype.animate = function (...args) {
      if (this.classList?.contains("computer-detail")) window.__flips.push(JSON.stringify(args[0]));
      return animate.apply(this, args);
    };
  });
  await installStubs(page, state);
  if (state.run) {
    const base = `/api/conversations/${state.run.conversation_id}`;
    await page.route("**/api/**", route => {
      const url = new URL(route.request().url());
      const json = body => route.fulfill({ json: body });
      if (url.pathname === base + "/runs") return json({ runs: [state.run] });
      if (url.pathname === base + "/tools") return url.searchParams.has("run_ids") ? json({ summaries: [] }) : json({ activities: [state.activity], summaries: [], tool_count: 1, has_more: false });
      if (url.pathname === "/api/automation-settings") return json({ items: [{ key: "widget_computer_auto", value: true }] });
      return route.fallback();
    });
  }
  await page.goto(origin + "/");
  await page.evaluate(theme => { document.documentElement.dataset.theme = theme; }, theme);
  // On a phone the conversation list comes first.
  if (width < 700) await page.locator(".conversation-row").first().click();
  const button = page.locator("[data-computer-toggle]").first();
  await button.waitFor();
  return { context, page, errors, button };
}

const ratio = async page => page.locator("[data-desktop-frame]").first().evaluate(element => { const box = element.getBoundingClientRect(); return box.width / box.height; });
const within = (value, label) => assert.ok(Math.abs(value / TARGET - 1) <= 0.02, `${label}: frame ratio ${value.toFixed(3)} is not within 2% of ${TARGET}`);
const shell = (page, kind) => page.locator(`.desktop-floating-shell${kind ? "." + kind : ""}`);
const flush = page => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
const shot = (page, name) => page.screenshot({ path: `${output}/${name}.png` });

// Samples the frame's ratio on every animation frame, so first paint and the loading period are both covered.
const record = page => page.evaluate(() => {
  window.__ratios = [];
  const sample = () => {
    const frame = document.querySelector("[data-desktop-frame]");
    if (frame) { const box = frame.getBoundingClientRect(); if (box.width) window.__ratios.push(box.width / box.height); }
    window.__sampler = requestAnimationFrame(sample);
  };
  sample();
});
const samples = async page => { const values = await page.evaluate(() => { cancelAnimationFrame(window.__sampler); return window.__ratios; }); assert.ok(values.length > 0, "no frame was ever painted"); return values; };

try {
  // 1. Loading: small window, frame is 16:10 from the first paint, placeholder says what is happening.
  {
    const state = { info: info("starting"), capture: "pending", requests: [] };
    const { context, page, errors, button } = await open({ state });
    await record(page);
    await button.click();
    await shell(page, "is-small").waitFor();
    await page.getByText("Waking the Bot computer").waitFor();
    await page.waitForTimeout(1600);
    for (const value of await samples(page)) within(value, "small loading");
    const box = await shell(page, "is-small").boundingBox();
    const frame = await page.locator("[data-desktop-frame]").boundingBox();
    // Wide browser windows dock the small screen in the widget column; narrower ones float it over the chat.
    if (await shell(page, "is-docked").count()) {
      const card = await page.locator(".widget-column").boundingBox();
      assert.ok(frame.width >= 300 && frame.width <= 480 && box.x >= card.x - 1 && box.x + box.width <= card.x + card.width + 1, `docked frame ${frame.width} sits inside its card`);
    } else {
      assert.ok(frame.width >= 360 && frame.width <= 420, `small frame width ${frame.width}`);
      const composer = await page.locator(".composer").first().boundingBox();
      assert.ok(box.y + box.height <= composer.y + 1, `small window (${box.y + box.height}) must sit above the composer (${composer.y})`);
      assert.ok(box.x + box.width <= 1440 && box.x >= 0, "small window inside the viewport");
    }
    assert.equal(await shell(page, "is-expanded").count(), 0, "the button opens the small window first");
    await page.waitForTimeout(2200);
    assert.doesNotMatch(await page.locator(".desktop-placeholder-line").innerText(), /\d+\s?(s|秒)\b|·/, "the status line has no seconds counter");
    assert.equal(await page.locator(".tb-device-empty").count(), 1, "the panel draws its dot ground");
    assert.equal(await page.getByRole("switch").count(), 1, "the small window's chin holds the Bot / You switch");
    await shot(page, "small-loading-light-1440");
    // Hibernation states are named, not shown as a generic boot.
    state.info = info("resuming");
    await page.getByText(/Waking the Bot computer/).waitFor({ timeout: 6000 });
    // A computer that turns off while the window is open stays off: the window woke it only when it opened.
    state.wakes = 0;
    state.info = info("hibernated");
    await page.getByText("Off", {exact: true}).waitFor({ timeout: 6000 });
    await page.waitForTimeout(3200); // two more polls
    assert.equal(state.wakes, 0, "an open window does not wake a computer that turned off");
    assert.equal(await page.locator(".desktop-placeholder-action").count(), 1, "the off screen offers Turn on");
    assert.deepEqual(errors, []);
    results.push("small loading");
    await context.close();
  }

  // 1b. Opening the window wakes a hibernated computer; asleep is normal, so no banner across the top.
  {
    const state = { info: info("hibernated"), capture: "image", requests: [], wakes: 0 };
    state.onWake = () => {
      state.info = info("resuming", { phase: "restoring" });
      setTimeout(() => { state.info = info("ready"); }, 2500);
    };
    const { context, page, errors, button } = await open({ state });
    // The info read may have answered before this line (waiting for the response races the page load): the header button is the proof it was read.
    await page.waitForFunction(() => document.querySelector("[data-computer-toggle]") !== null);
    await page.waitForTimeout(2200); // two more polls
    assert.equal(await page.locator(".computer-preparing").count(), 0, "no banner for a hibernated computer");
    assert.equal(state.wakes, 0, "nothing wakes it before the window opens");
    await button.click();
    await shell(page, "is-small").waitFor();
    await page.getByText("Waking · Restoring session").waitFor({ timeout: 6000 });
    assert.equal(state.wakes, 1, "opening the small window wakes the Bot computer once");
    assert.equal(await page.locator(".computer-preparing").count(), 0, "no banner while the window shows the waking state");
    await page.locator("[data-desktop-frame].desktop-live-screen").waitFor({ timeout: 15000 });
    assert.equal(state.wakes, 1, "a single wake request in total");
    assert.equal(await page.locator(".desktop-placeholder").count(), 0, "the viewer connected by itself once ready");
    assert.deepEqual(errors, []);
    results.push("wake on open");
    await context.close();
    // Real problems still get the banner.
    const stopped = await open({ state: { info: info("stopped"), capture: "image", requests: [] } });
    await stopped.page.locator(".computer-preparing").waitFor({ timeout: 6000 });
    await stopped.context.close();
    // An organization computer the organization has not set up names that, in the banner and in the window.
    const missing = await open({ state: { info: info("error", { kind: "e2b", error_code: "org_resource_missing" }), capture: "image", requests: [] } });
    await missing.page.locator(".computer-preparing").waitFor({ timeout: 6000 });
    assert.match(await missing.page.locator(".computer-preparing").innerText(), /Your organization hasn't provisioned a Bot computer\. Contact an administrator\./, "the banner names the missing organization computer");
    assert.doesNotMatch(await missing.page.locator(".computer-preparing").innerText(), /failed to start/, "not the generic failure");
    await missing.button.click();
    await shell(missing.page, "is-small").waitFor();
    await missing.page.getByText("Your organization hasn't provisioned this computer. Contact an administrator.").first().waitFor({ timeout: 6000 });
    assert.deepEqual(missing.errors, []);
    results.push("organization computer not provisioned is named");
    await missing.context.close();
  }

  // 1c. The power button (a computer that has one: E2B). Lit while on; off turns the computer off (files kept) with no wake
  //     after it; on wakes it; a busy computer stays on and says why; a computer without one (the VM) shows no button but
  //     its off screen still offers Turn on.
  {
    const state = { info: info("ready", { kind: "e2b", can_sleep: true }), capture: "image", requests: [], wakes: 0, sleeps: 0 };
    state.onWake = () => {
      state.info = info("resuming", { kind: "e2b", can_sleep: true });
      setTimeout(() => { state.info = info("ready", { kind: "e2b", can_sleep: true }); }, 1500);
    };
    const { context, page, errors, button } = await open({ state });
    await button.click();
    await shell(page, "is-small").waitFor();
    const power = page.locator(".desktop-control-power");
    await power.waitFor();
    assert.equal(await power.getAttribute("aria-pressed"), "true", "on: the power button is pressed");
    assert.ok(await power.evaluate(element => element.classList.contains("is-on")), "on: the power button is lit");
    await page.locator("[data-desktop-frame].desktop-live-screen").waitFor({ timeout: 15000 });
    await page.locator("[data-desktop-frame]").first().hover();
    await page.waitForTimeout(700);
    await shot(page, "power-on-small-light-1440");

    state.sleepError = "computer_busy";
    await power.click();
    await page.locator(".desktop-power-note").waitFor({ timeout: 6000 });
    assert.match(await page.locator(".desktop-power-note").innerText(), /A Bot is using it/, "a busy computer says why it stays on");
    assert.equal(await power.getAttribute("aria-pressed"), "true", "a refused turn-off leaves it on");
    delete state.sleepError;

    await power.click();
    await page.getByText("Off", {exact: true}).waitFor({ timeout: 6000 });
    assert.equal(state.sleeps, 2, "one refused and one accepted turn-off");
    assert.equal(await power.getAttribute("aria-pressed"), "false", "off: the power button is not pressed");
    assert.equal(await page.locator(".desktop-power-note").count(), 0, "the note clears");
    await page.waitForTimeout(3200);
    assert.equal(state.wakes, 0, "nothing wakes a computer the person turned off");
    await shot(page, "power-off-small-light-1440");

    await power.click();
    await page.locator("[data-desktop-frame].desktop-live-screen").waitFor({ timeout: 15000 });
    assert.equal(state.wakes, 1, "the power button turns it on once");
    assert.equal(await power.getAttribute("aria-pressed"), "true", "on again");
    // The big window carries the same button with its other controls.
    await page.locator(".desktop-enlarge, [data-desktop-frame]").first().click();
    await shell(page, "is-expanded").waitFor();
    await page.waitForTimeout(700);
    await shot(page, "power-on-big-light-1440");
    await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
    await page.waitForTimeout(300);
    await shot(page, "power-on-big-dark-1440");
    await page.evaluate(() => { document.documentElement.dataset.theme = "light"; });
    await page.keyboard.press("Escape");
    await shell(page, "is-small").waitFor();

    state.ownership = { owner: { kind: "bot", bot_id: "bot-synthetic" }, waiting: [] };
    await page.waitForFunction(() => document.querySelector(".desktop-control-power")?.disabled === true, null, { timeout: 6000 });
    assert.match(await power.getAttribute("data-hint"), /In use/, "a computer in use cannot be turned off, and the hint says so");
    assert.deepEqual(errors, []);
    results.push("power button");
    await context.close();

    const vm = { info: info("hibernated"), capture: "image", requests: [], wakes: 0 };
    vm.onWake = () => { vm.info = info("resuming"); };
    const second = await open({ state: vm });
    await second.button.click();
    await shell(second.page, "is-small").waitFor();
    await second.page.waitForFunction(() => document.querySelector(".desktop-placeholder") !== null);
    assert.equal(await second.page.locator(".desktop-control-power").count(), 0, "a computer without a power button shows none");
    for (let i = 0; i < 40 && vm.wakes === 0; i++) await second.page.waitForTimeout(100);
    assert.equal(vm.wakes, 1, "opening the window still wakes a hibernated VM once");
    await second.context.close();
  }

  // 2. Ready: click -> big, Escape -> small, shrink/expand controls, close; last size is remembered for the page only.
  {
    const state = { info: info("ready"), capture: "image", requests: [] };
    const { context, page, errors, button } = await open({ state });
    await record(page);
    await button.click();
    await shell(page, "is-small").waitFor();
    await page.locator(".computer-detail.desktop-live-screen, [data-desktop-frame].desktop-live-screen").first().waitFor({ timeout: 10000 }).catch(() => undefined);
    await page.locator("img.computer-screen, video").first().waitFor({ state: "attached", timeout: 10000 });
    await flush(page);
    within(await ratio(page), "small ready");
    await shot(page, "small-ready-light-1440");
    // Hover reveals the panel's glass controls, 8px inside the top-right corner of the screen: enlarge, then close.
    await page.locator("[data-desktop-frame]").hover();
    const controls = await page.locator(".tb-device-ctl").boundingBox();
    const smallScreen = await page.locator("[data-desktop-frame]").boundingBox();
    assert.ok(Math.abs(smallScreen.x + smallScreen.width - (controls.x + controls.width) - 8) <= 3 && Math.abs(controls.y - smallScreen.y - 8) <= 3, "controls sit 8px inside the screen's top-right corner");
    assert.deepEqual(await page.locator(".tb-device-ctl button").evaluateAll(buttons => buttons.map(button => button.getAttribute("aria-label"))), ["Enlarge Bot computer", "Close Bot computer"], "two controls, enlarge then close");
    await page.waitForTimeout(1100); // the CRT reveal of the first picture
    await page.evaluate(() => { window.__flips.length = 0; });
    await page.locator("[data-desktop-frame]").click({ position: { x: 40, y: 80 } });
    await shell(page, "is-expanded").waitFor();
    assert.equal(await shell(page, "is-expanded").getAttribute("role"), "dialog");
    assert.equal(await shell(page, "is-small").count(), 0);
    assert.equal((await page.evaluate(() => window.__flips)).length, 1, "small -> big opens with one in-place fade");
    assert.deepEqual(JSON.parse((await page.evaluate(() => window.__flips))[0]), [{ opacity: 0 }, { opacity: 1 }], "enlarging never translates or scales from a corner");
    await page.waitForTimeout(400);
    within(await ratio(page), "big ready");
    for (const value of await samples(page)) within(value, "ready (small, expanding, big)");
    assert.ok(await page.getByRole("switch").isVisible(), "control switch in the big window");
    await shot(page, "big-ready-light-1440");
    await page.keyboard.press("Escape");
    await shell(page, "is-small").waitFor();
    assert.equal(await shell(page, "is-expanded").count(), 0, "Escape shrinks big to small");
    await page.locator("[data-desktop-frame]").hover();
    await page.locator(".tb-device-ctl").getByRole("button", { name: /^(Enlarge|Shrink) Bot computer$/ }).click();
    await shell(page, "is-expanded").waitFor();
    await page.getByRole("button", { name: "Shrink Bot computer" }).click();
    await shell(page, "is-small").waitFor();
    // Close from big removes the window entirely; the header button always reopens small.
    await page.locator(".tb-device-ctl").getByRole("button", { name: /^(Enlarge|Shrink) Bot computer$/ }).click();
    await shell(page, "is-expanded").waitFor();
    await page.getByRole("button", { name: "Close Bot computer" }).click();
    await page.waitForFunction(() => !document.querySelector(".desktop-floating-shell"));
    await button.click();
    await shell(page, "is-small").waitFor();
    assert.equal(await shell(page, "is-expanded").count(), 0, "every open from the header button starts small");
    await page.locator("[data-desktop-frame]").hover();
    await page.getByRole("button", { name: "Close Bot computer" }).click();
    await page.waitForFunction(() => !document.querySelector(".desktop-floating-shell"));
    await page.reload();
    await page.locator("[data-computer-toggle]").first().click();
    await shell(page, "is-small").waitFor();
    assert.deepEqual(errors, []);
    results.push("ready small/big/close/escape");
    await context.close();
  }

  // 3. Dark theme screenshots.
  {
    const state = { info: info("ready"), capture: "image", requests: [] };
    const { context, page } = await open({ theme: "dark", state });
    await page.locator("[data-computer-toggle]").first().click();
    await shell(page, "is-small").waitFor();
    await page.locator("img.computer-screen, video").first().waitFor({ state: "attached", timeout: 10000 });
    await page.waitForTimeout(1100);
    await shot(page, "small-ready-dark-1440");
    await page.locator("[data-desktop-frame]").click({ position: { x: 40, y: 80 } });
    await shell(page, "is-expanded").waitFor();
    await page.waitForTimeout(400);
    await shot(page, "big-ready-dark-1440");
    await context.close();
    const loading = await open({ theme: "dark", state: { info: info("starting"), capture: "pending" } });
    await loading.page.locator("[data-computer-toggle]").first().click();
    await shell(loading.page, "is-small").waitFor();
    await loading.page.waitForTimeout(1200);
    await shot(loading.page, "small-loading-dark-1440");
    await loading.context.close();
    const failed = await open({ theme: "dark", state: { info: info("ready"), capture: "fail" } });
    await failed.button.click();
    await failed.page.locator("[data-desktop-frame] [role=alert]").waitFor({ timeout: 15000 });
    await shot(failed.page, "small-failure-dark-1440");
    await failed.context.close();
    const sheet = await open({ width: 390, height: 844, state: { info: info("ready"), capture: "image" } });
    await sheet.button.click();
    await sheet.page.locator("img.computer-screen, video").first().waitFor({ state: "attached", timeout: 10000 });
    await sheet.page.waitForTimeout(1200);
    await shot(sheet.page, "sheet-ready-light-390");
    await sheet.context.close();
  }

  // 4. Reduced motion: nothing animates or transitions on the way up.
  {
    const state = { info: info("ready"), capture: "image", requests: [] };
    const { context, page, errors, button } = await open({ reducedMotion: true, state });
    await button.click();
    await shell(page, "is-small").waitFor();
    await page.locator("img.computer-screen, video").first().waitFor({ state: "attached", timeout: 10000 });
    await page.waitForTimeout(1100); // the CRT reveal of the first picture
    await page.waitForTimeout(300);
    await page.evaluate(() => { window.__flips.length = 0; });
    await page.locator("[data-desktop-frame]").click({ position: { x: 40, y: 80 } });
    await shell(page, "is-expanded").waitFor();
    const running = await page.evaluate(() => document.getAnimations().filter(animation => {
      const target = animation.effect?.target;
      return target?.closest?.(".desktop-floating-shell") && animation.playState === "running";
    }).map(animation => `${animation.constructor.name}:${animation.transitionProperty ?? animation.animationName ?? "waapi"}`));
    assert.deepEqual(running, [], "reduced motion leaves no running transition or animation on the window");
    assert.equal((await page.evaluate(() => window.__flips)).length, 0, "reduced motion skips the fade");
    await page.keyboard.press("Escape");
    await shell(page, "is-small").waitFor();
    assert.deepEqual(errors, []);
    results.push("reduced motion");
    await context.close();
  }

  // 5. Mobile: the button opens the big view directly, as a full-screen sheet.
  {
    const state = { info: info("starting"), capture: "pending", requests: [] };
    const { context, page, errors, button } = await open({ width: 390, height: 844, state });
    await record(page);
    await button.click();
    await shell(page, "is-expanded").waitFor();
    assert.equal(await shell(page, "is-small").count(), 0, "no small window on mobile");
    await shell(page, "is-sheet").waitFor();
    const sheet = await shell(page, "is-sheet").boundingBox();
    // Rounded: WebKit lays out in 1/64 px, so a full-height sheet can measure 843.984375.
    assert.deepEqual([sheet.x, sheet.y, sheet.width, sheet.height].map(Math.round), [0, 0, 390, 844], "the sheet fills the screen");
    await page.waitForTimeout(800);
    for (const value of await samples(page)) within(value, "mobile loading");
    assert.equal(await page.getByRole("button", { name: /Enlarge|Shrink/ }).count(), 0, "the sheet has no small form to shrink to");
    assert.ok(await page.getByRole("switch").isVisible(), "control switch stays reachable on the sheet");
    assert.ok(await page.getByRole("button", { name: "Close Bot computer" }).isVisible());
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "no horizontal overflow");
    await shot(page, "sheet-loading-light-390");
    await page.getByRole("button", { name: "Close Bot computer" }).click();
    await page.waitForFunction(() => !document.querySelector(".desktop-floating-shell"));
    assert.deepEqual(errors, []);
    results.push("mobile sheet");
    await context.close();
  }

  // 6. Failure: a one-line reason and Retry inside the frame, which keeps its shape; Retry recovers.
  {
    const state = { info: info("ready"), capture: "fail", requests: [] };
    const { context, page, errors, button } = await open({ state });
    await record(page);
    await button.click();
    await shell(page, "is-small").waitFor();
    const alert = page.locator("[data-desktop-frame] [role=alert]");
    await alert.waitFor({ timeout: 15000 });
    assert.match(await alert.innerText(), /Can't reach the desktop right now|Bot computer connection unavailable/);
    const retry = page.locator("[data-desktop-frame]").getByRole("button", { name: "Retry" });
    assert.ok(await retry.isVisible(), "Retry sits inside the frame");
    for (const value of await samples(page)) within(value, "failure");
    await shot(page, "small-failure-light-1440");
    await page.keyboard.press("Tab");
    state.capture = "image";
    await retry.click();
    await page.locator("[data-desktop-frame].desktop-live-screen").waitFor({ timeout: 15000 });
    assert.equal(await page.locator(".desktop-placeholder").count(), 0, "Retry brings the picture back");
    assert.deepEqual(errors, []);
    results.push("failure + retry");
    await context.close();
    const mobile = await open({ width: 390, height: 844, state: { info: info("ready"), capture: "fail" } });
    await mobile.button.click();
    await mobile.page.locator("[data-desktop-frame] [role=alert]").waitFor({ timeout: 15000 });
    await shot(mobile.page, "sheet-failure-light-390");
    await mobile.context.close();
  }
  // 7. A Bot using the computer opens the widget by itself, without a pill. The header button reports the
  //    power state (green on / neutral off, with aria-label + title, not colour alone) and a static dot while a Bot drives it.
  {
    const state = { info: info("hibernated"), capture: "image", requests: [], ...computerWork("run-1") };
    const { context, page, errors, button } = await open({ state });
    const bg = () => button.evaluate(element => getComputedStyle(element).backgroundColor);
    // The info read may have answered before this line (waiting for the response races the page load): the header button is the proof it was read.
    await page.waitForFunction(() => document.querySelector("[data-computer-toggle]") !== null);
    await page.waitForTimeout(1500);
    assert.equal(await button.getAttribute("data-computer-state"), "off");
    assert.equal(await button.getAttribute("aria-label"), "Bot computer, off");
    // V3 PR 3.2: the kit IconButton names itself with the Hint (data-hint) in place of the native title; the aria-label above stays.
    assert.equal(await button.getAttribute("data-hint"), "Bot computer, off");
    assert.equal(await button.evaluate(element => element.classList.contains("is-on")), false, "neutral when asleep");
    const neutral = await bg();
    // The computer comes up (nothing opens), then a Bot starts driving it.
    state.info = info("ready");
    // A settled (hibernated) computer is re-read every 30 s; the page re-reads at once when it becomes visible again.
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await page.waitForFunction(() => document.querySelector("[data-computer-toggle]")?.getAttribute("data-computer-state") === "on", null, { timeout: 8000 });
    assert.equal(await button.getAttribute("aria-label"), "Bot computer, on");
    await page.waitForTimeout(400); // past the colour transition
    const green = await bg();
    assert.notEqual(green, neutral, "the button changes colour when the Bot computer is on");
    const [r, g, b, a] = await page.evaluate(css => { const c = document.createElement("canvas").getContext("2d", { willReadFrequently: true }); c.clearRect(0, 0, 1, 1); c.fillStyle = css; c.fillRect(0, 0, 1, 1); return Array.from(c.getImageData(0, 0, 1, 1).data); }, green);
    assert.ok(a > 0 && g > r && g > b, `powered-on background ${green} (rgba ${r},${g},${b},${a}) is green`);
    state.ownership = state.lease;
    await page.waitForFunction(() => document.querySelector("[data-computer-toggle]")?.getAttribute("data-computer-state") === "driven", null, { timeout: 8000 });
    assert.match(await button.getAttribute("aria-label"), /Mochi is working in it/);
    assert.equal(await page.locator(".computer-driven-dot").count(), 1, "a small dot marks a Bot driving the Bot computer");
    assert.equal(await page.locator(".computer-driven-dot").evaluate(element => getComputedStyle(element).animationName), "none", "the dot does not animate");
    // A Bot taking the desktop in this conversation opens the Computer widget by itself (Automatic behavior, on by default): docked in the
    // chat column as the bare monitor, with frames, and no pill.
    await shell(page, "is-small").waitFor({ timeout: 6000 });
    assert.equal(await shell(page, "is-docked").count(), 1, "the widget is the docked monitor");
    assert.equal(await page.locator('[data-card="computer"] .context-card-header').count(), 0, "no card header: the Bot computer is the bare monitor");
    await page.locator("[data-desktop-frame].desktop-live-screen").waitFor({ timeout: 6000 });
    assert.equal(await page.getByText(/is using the Bot computer/).count(), 0, "no 'using the Bot computer' pill");
    assert.equal(await page.locator("[data-computer-toggle]").count(), 1, "one computer launcher in the header");
    await shot(page, "quiet-open-driven-light-1440");
    // Back to neutral when the computer sleeps.
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Close Bot computer" }).click().catch(() => undefined);
    state.ownership = { owner: null, waiting: [] };
    state.info = info("hibernated");
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await page.waitForFunction(() => document.querySelector("[data-computer-toggle]")?.getAttribute("data-computer-state") === "off", null, { timeout: 8000 });
    assert.deepEqual(errors, []);
    results.push("power button + the Bot taking the desktop opens the widget");
    await context.close();
  }

  // 8. Placement: the floating small form is a mini window over the chat. It no longer pushes the messages aside (no --desktop-reserve);
  //    wide pages keep it docked in the column. Its default is the bottom-right corner, above the composer.
  for (const [width, height] of [[1440, 900], [1180, 820], [1024, 768]]) {
    const messages = Array.from({ length: 14 }, (_, index) => ({ id: `m${index}`, seq: index + 1, conversation_id: "conv-synthetic", role: index % 2 ? "assistant" : "user", content: "Synthetic message ".repeat(14), created_at: "2026-10-09T12:00:00Z" }));
    const state = { info: info("ready"), capture: "image", requests: [], messages };
    const { context, page, errors, button } = await open({ width, height, state });
    const column = () => page.evaluate(() => { const scroll = document.querySelector(".message-scroll"); return { padding: getComputedStyle(scroll).paddingRight, width: scroll.clientWidth }; });
    await page.getByText("Synthetic message").first().waitFor();
    const before = await column();
    await button.click();
    await shell(page, "is-small").waitFor();
    await page.locator("img.computer-screen, video").first().waitFor({ state: "attached", timeout: 10000 });
    await page.waitForTimeout(500);
    if (width < 1100) assert.deepEqual(await column(), before, `${width}: opening the floating window does not move the messages`);
    assert.equal(await page.evaluate(() => document.documentElement.hasAttribute("data-desktop-reserve") || document.documentElement.style.getPropertyValue("--desktop-reserve") !== ""), false, "no --desktop-reserve");
    if (width < 1100) {
      const box = await shell(page, "is-small").boundingBox();
      const composer = await page.locator(".composer .composer-row").first().boundingBox();
      assert.ok(Math.abs(box.x + box.width - (width - 20)) <= 2, `${width}: default sits at the right edge, 20px in (${box.x + box.width})`);
      assert.ok(box.y + box.height <= composer.y, "window ends above the composer");
      assert.equal(await page.locator(".composer textarea, .composer [contenteditable]").first().isVisible(), true, "composer input stays visible");
    }
    await shot(page, `quiet-placement-${width}`);
    await page.locator("[data-desktop-frame]").hover();
    await page.getByRole("button", { name: "Close Bot computer" }).click();
    await page.waitForFunction(() => !document.querySelector(".desktop-floating-shell"));
    assert.deepEqual(errors, []);
    console.log(`placement ${width}x${height}: ${width < 1100 ? "floating" : "docked"}`);
    await context.close();
  }
  results.push("placement");

  // 9. The mini window: drag, snap to four corners, Alt places freely, remembered as corner + offset, context menu and keyboard move it,
  //    a drag is not a click, reduced motion jumps. Floating form only (1024 wide).
  for (const reducedMotion of [false, true]) {
    const state = { info: info("ready"), capture: "image", requests: [] };
    const { context, page, errors, button } = await open({ width: 1024, height: 768, state, reducedMotion });
    await button.click();
    await shell(page, "is-small").waitFor();
    await page.locator("img.computer-screen, video").first().waitFor({ state: "attached", timeout: 10000 });
    await page.waitForTimeout(1200);
    const box = () => shell(page, "is-small").boundingBox();
    const stored = () => page.evaluate(() => JSON.parse(localStorage.getItem("tofi.pip.v1") ?? "null"));
    const drag = async (to, { alt = false, from } = {}) => {
      const b = await box();
      const start = from ?? { x: b.x + b.width / 2, y: b.y + b.height / 2 };
      await page.mouse.move(start.x, start.y);
      if (alt) await page.keyboard.down("Alt");
      await page.mouse.down();
      await page.mouse.move((start.x + to.x) / 2, (start.y + to.y) / 2, { steps: 6 });
      await page.mouse.move(to.x, to.y, { steps: 6 });
      await page.mouse.up();
      if (alt) await page.keyboard.up("Alt");
      await page.waitForFunction(() => !document.querySelector(".desktop-floating-shell")?.dataset.pip, null, { timeout: 2000 });
    };
    const label = reducedMotion ? "reduced motion" : "motion";
    const shortOf = (b, w, h) => ({ left: Math.abs(b.x - 20) <= 2, right: Math.abs(b.x + b.width - (w - 20)) <= 2, top: Math.abs(b.y - 64) <= 2 });
    // Dragging to the top-left snaps to that corner (the title bar is 64px clear); a drag does not enlarge the screen.
    await drag({ x: 150, y: 120 });
    let b = await box();
    assert.ok(shortOf(b, 1024, 768).left && shortOf(b, 1024, 768).top, `${label}: snapped to the top-left corner (${b.x},${b.y})`);
    assert.equal(await shell(page, "is-expanded").count(), 0, `${label}: a drag is not a click`);
    assert.deepEqual(await stored(), { corner: "tl", dx: 0, dy: 0, size: 392 });
    await drag({ x: 900, y: 120 });
    b = await box();
    assert.ok(shortOf(b, 1024, 768).right && shortOf(b, 1024, 768).top, `${label}: top-right`);
    await drag({ x: 150, y: 700 });
    b = await box();
    const composer = await page.locator(".composer .composer-row").first().boundingBox();
    assert.ok(Math.abs(b.x - 20) <= 2 && b.y + b.height <= composer.y, `${label}: bottom-left ends above the composer`);
    // Alt places freely: it stays where it was let go (offset from the nearest corner), and no spring runs.
    await drag({ x: 560, y: 260 }, { alt: true });
    b = await box();
    const free = await stored();
    assert.ok(b.x > 150 && b.x < 700 && b.y > 100 && b.y < 400, `${label}: Alt keeps the window where it was let go (${b.x},${b.y})`);
    assert.ok(free.dx !== 0 || free.dy !== 0, "a free place is stored as corner + offset");
    // The place survives a reload.
    await page.reload();
    await page.locator("[data-computer-toggle]").first().click();
    await shell(page, "is-small").waitFor();
    await page.waitForTimeout(300);
    const again = await box();
    assert.ok(Math.abs(again.x - b.x) <= 2 && Math.abs(again.y - b.y) <= 2, `${label}: position remembered across a reload`);
    // The menu is the keyboard and screen-reader way to move it.
    await page.locator("[data-desktop-frame]").first().click({ button: "right" });
    await page.getByRole("menuitem", { name: "Move to bottom right" }).click();
    await page.waitForTimeout(100);
    b = await box();
    assert.ok(Math.abs(b.x + b.width - 1004) <= 2, `${label}: menu moved it to the bottom right`);
    await page.locator("[data-desktop-frame]").first().click({ button: "right" });
    await page.getByRole("menuitemradio", { name: "Small" }).click();
    await page.waitForTimeout(150);
    b = await box();
    assert.ok(Math.abs(b.width - 280) <= 1, `${label}: the menu sets the size (${b.width})`);
    // Arrow keys on the screen button move it by 16 px; Alt + arrow snaps to that side's corner.
    await page.locator(".desktop-enlarge").focus();
    const x0 = (await box()).x;
    // Motion applies a placement on the next frame.
    const nextFrame = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await page.keyboard.press("ArrowLeft");
    await nextFrame();
    assert.ok(Math.abs(x0 - (await box()).x - 16) <= 1, `${label}: ArrowLeft moves 16px`);
    await page.keyboard.press("Alt+ArrowLeft");
    await nextFrame();
    b = await box();
    assert.ok(Math.abs(b.x - 20) <= 2, `${label}: Alt+ArrowLeft snaps to the left corner`);
    // A click on the screen still enlarges in place, wherever the mini window was moved.
    await page.evaluate(() => { window.__flips.length = 0; });
    await page.locator(".desktop-enlarge").click();
    await shell(page, "is-expanded").waitFor();
    if (!reducedMotion) assert.equal((await page.evaluate(() => window.__flips)).length, 1, "enlarging from the moved window is one in-place fade");
    assert.ok(["", "none"].includes(await page.evaluate(() => document.querySelector(".desktop-floating-shell").style.transform)), "the big window carries no placement transform");
    await page.keyboard.press("Escape");
    await shell(page, "is-small").waitFor();
    assert.deepEqual(errors, []);
    await context.close();
  }
  results.push("mini window drag/menu/keyboard");

  // 10. A narrow desktop layout opens the mini window while TOFI is in front.
  {
    const state = { info: info("ready"), capture: "image", requests: [], ...computerWork("run-2") };
    const { context, page, errors } = await open({ width: 1024, height: 768, state });
    await page.waitForTimeout(800);
    assert.equal(await shell(page).count(), 0, "closed until a Bot takes the computer");
    state.ownership = state.lease;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await shell(page, "is-small").waitFor({ timeout: 8000 });
    assert.equal(await shell(page, "is-docked").count(), 0, "narrow page: the floating mini window, not the column");
    assert.equal(await shell(page, "is-expanded").count(), 0);
    assert.deepEqual(errors, []);
    await context.close();
  }
  results.push("auto-show on a narrow page");

  // A browser session stays in the chat, as does a desktop session on a phone.
  // Even if the preview is unavailable the full desktop must stay closed.
  for (const [mode, width] of [["browser", 1440], ["desktop", 390]]) {
    const state = { info: info("ready"), capture: "image", requests: [], ...computerWork(`run-${mode}`, mode) };
    const { context, page, errors } = await open({ width, height: 844, state });
    const preview = `/api/runs/${state.run.id}/${mode}-preview`;
    await page.route(`**${preview}`, route => route.fulfill({ status: 409, json: { error: { code: "preview_unavailable" } } }));
    state.ownership = state.lease;
    const frame = page.locator(`.computer-session[data-mode="${mode}"][data-state="live"] .computer-session-frame`);
    await frame.getByText("Preview unavailable. Retrying…").waitFor({ timeout: 10000 });
    assert.ok(!state.requests.some(path => path.endsWith("-preview")), "no request for another preview mode or run");
    assert.equal(await shell(page).count(), 0, `${mode} at ${width}px stays inline`);
    assert.equal(state.requests.includes("/api/computers/firecracker/actions"), false, "no whole-desktop capture");
    assert.deepEqual(errors, []);
    await context.close();
  }
  results.push("browser and phone previews stay in chat");

  // 11. A computer step's live line ends in a look button: it opens the mini window by hand, whatever the automatic setting says.
  {
    const state = { info: info("ready"), capture: "image", requests: [], ...computerWork("run_live") };
    const { context, page, errors } = await open({ width: 1024, height: 768, state });
    const look = page.locator(".computer-look");
    await look.waitFor({ timeout: 8000 });
    assert.equal(await shell(page).count(), 0, "nothing opens by itself here (no Bot holds the computer)");
    await look.click();
    await shell(page, "is-small").waitFor();
    await page.evaluate(() => document.querySelector(".desktop-floating-shell").setAttribute("data-flash-probe", ""));
    await look.click();
    assert.equal(await shell(page, "is-small").count(), 1, "look on an open window keeps one window");
    assert.deepEqual(errors, []);
    await context.close();
  }
  results.push("look button");
  await exerciseBrowserEntry(browser, origin);
  console.log(`PASS computer window: ${results.join("; ")}`);
} finally {
  await browser.close();
  await server.close();
}
