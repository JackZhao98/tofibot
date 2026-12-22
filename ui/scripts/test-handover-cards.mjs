// Handover cards (request_takeover / request_connection): render, buttons, mobile width, answer bodies,
// handover binding, release-before-answer, and per-key interaction cost. Synthetic only: Vite dev server for
// the real App, Playwright stubs for every /api/* call.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> npm run test:handover-cards
import assert from "node:assert/strict";
import { installStubs, launch, screenImage, startUi } from "./computer-window-fixture.mjs";

const { server, origin } = await startUi();
const browser = await launch();
const NOW = "2026-10-20T12:00:00Z";
const base = { conversation_id: "conv-synthetic", bot_id: "bot-synthetic", run_id: "run-1", type: "question", created_at: NOW, updated_at: NOW, status: "pending" };
const takeover = (extra = {}) => ({ ...base, question_id: "q-take", question_type: "takeover", question: "Enter the verification code for your account.", source_url: "https://login.example.test", ...extra });
const connection = (extra = {}) => ({ ...base, question_id: "q-conn", question_type: "connection", question: "Connect Notes so I can file the summary.", target: "notes", ...extra });
const results = [];
// The server keeps a picture of the Bot computer just before the takeover card (work trace action handover.snapshot).
const snapshot = (extra = {}) => ({ run_id: "run-1", seq: 3, attachment_id: "att-snap", taken_at: "2026-10-20T11:59:58Z", action: "handover.snapshot", label: "takeover", redacted: false, ...extra });

async function open({ question, mobile = false, vm = true, vmStatus = "pending", captures = [], reducedMotion = false, pendingCapture = false, rejectRelease = false }) {
  const context = await browser.newContext({ ...(mobile ? { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true } : { viewport: { width: 1280, height: 900 } }), ...(reducedMotion ? { reducedMotion: "reduce" } : {}) });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const state = { questions: [question], requests: [], vmStatus, rejectRelease };
  await installStubs(page, { info: { kind: "firecracker", state: "ready" }, requests: [], ...(pendingCapture ? { capture: "pending" } : {}) });
  await page.route("**/api/**", async route => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    const json = (body, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    const body = request.method() === "POST" ? request.postData() : null;
    if (p === "/api/questions") return json({ questions: state.questions });
    if (p === "/api/runs/run-1/captures") return json({ captures });
    if (p === "/api/attachments/att-snap") return route.fulfill({ status: 200, contentType: "image/svg+xml", body: Buffer.from(screenImage().split(",")[1], "base64") });
    if (p.startsWith("/api/questions/") && p.endsWith("/answer")) {
      state.requests.push({ path: p, body });
      const answered = { ...state.questions[0], status: "answered", answer: JSON.parse(body).result, updated_at: "2026-10-20T12:00:05Z" };
      if (state.answerStatus) return json({ error: { code: state.answerCode ?? "x", message: "x" } }, state.answerStatus);
      state.questions = [answered];
      return json({ question: answered });
    }
    if (p === "/api/computers/firecracker/actions") {
      const action = JSON.parse(request.postData() ?? "{}");
      if (action.action === "desktop.capture") state.captures = (state.captures ?? 0) + 1;
      if (action.action.startsWith("desktop.control.")) {
        if (action.action === "desktop.control.acquire" && state.rejectAcquire) {
          state.requests.push({ path: action.action, body: JSON.stringify(action.args), ok: false });
          if (state.holdAcquire) await state.holdAcquire;
          return json({ error: { code: state.rejectAcquire, message: "synthetic acquisition failure" } }, 409);
        }
        if (action.action === "desktop.control.release" && state.rejectRelease) {
          state.requests.push({ path: action.action, body: JSON.stringify(action.args), ok: false });
          return json({ ok: false, error: "synthetic release failure" }, 503);
        }
        state.requests.push({ path: action.action, body: JSON.stringify(action.args), ok: true });
        return json({ ok: true, result: { control_id: "ctl-1", lease_ms: 15000, renew_after_ms: 5000 } });
      }
      return route.fallback();
    }
    if (p === "/api/extensions/oauth-options") return json({ vm_available: vm, web_callback_origin: "", desktop_redirect_uri: "" });
    if (p === "/api/extensions/mcp") return json({ servers: [{ name: "notes", url: "https://mcp.example.test", oauth: { connected: false } }] });
    if (p === "/api/extensions/mcp/notes/oauth/vm/start") { state.requests.push({ path: p, body }); return json({ session_id: "s1", bot_id: "bot-synthetic", status: "pending" }); }
    if (p === "/api/extensions/mcp/notes/oauth/vm/s1/status") return json({ session_id: "s1", bot_id: "bot-synthetic", status: state.vmStatus });
    if (p === "/api/extensions/mcp/notes/oauth/vm/s1/cancel") { state.requests.push({ path: p, body }); return json({}); }
    return route.fallback();
  });
  await page.goto(origin + "/");
  if (mobile) await page.locator(".conversation-row").first().click();
  await page.locator(`[data-question-id="${question.question_id}"]`).waitFor({ timeout: 20000 });
  return { context, page, errors, state };
}
const answers = state => state.requests.filter(r => r.path.endsWith("/answer")).map(r => JSON.parse(r.body));
const noOverflow = async page => assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "no horizontal scroll");
const card = (page, id) => page.locator(`[data-question-id="${id}"]`);
// The screenshot is a button with the primary's name, so "Take over" names two controls: the primary is the last.
const press = (c, name) => c.getByRole("button", { name, exact: true }).last();
const ratio = async locator => { const box = await locator.boundingBox(); return box.width / box.height; };

try {
  // A card can expire in a second window before the Guest finishes checking.
  {
    const { context, page, state } = await open({ question: takeover(), captures: [snapshot()] });
    let resume;
    state.rejectAcquire = "handover_closed";
    state.holdAcquire = new Promise(resolve => { resume = resolve; });
    const acquiring = page.waitForRequest(request => request.postData()?.includes("desktop.control.acquire"));
    await press(card(page, "q-take"), "Take over").click();
    await acquiring;
    const dialog = page.getByRole("dialog");
    await dialog.locator(".takeover-still").waitFor();
    assert.equal(await dialog.locator("video").count(), 0, "no desktop stream while the tab is unverified");
    assert.equal(state.captures ?? 0, 0, "no fallback desktop capture while the tab is unverified");
    resume();
    await dialog.getByRole("alert").filter({ hasText: "request has ended" }).waitFor();
    assert.ok(await dialog.getByRole("button", { name: "I’m done, continue" }).isDisabled());
    assert.equal(await dialog.getByRole("button", { name: "Try again" }).count(), 0);
    assert.deepEqual(answers(state), []);
    await dialog.locator(".takeover-actions").getByRole("button", { name: "Back to chat" }).click();
    await dialog.waitFor({ state: "detached" });
    await context.close();
    results.push("an expired request never starts video or accepts completion");
  }
  // A long request must leave a reachable return button even in landscape.
  {
    const { context, page, state } = await open({ question: takeover({ question: "Long instruction. ".repeat(100) }), mobile: true, rejectRelease: true });
    await press(card(page, "q-take"), "Take over").click();
    await page.locator(".remote-desktop.in-control").waitFor();
    await page.setViewportSize({ width: 844, height: 390 });
    const dialog = page.getByRole("dialog");
    const back = dialog.locator(".takeover-actions").getByRole("button", { name: "Back to chat", exact: true });
    await back.scrollIntoViewIfNeeded();
    assert.ok((await back.boundingBox()).height >= 44, "Back to chat remains easy to tap");
    await back.click();
    await dialog.getByText("Couldn’t hand control back. Try again.").waitFor();
    assert.deepEqual(answers(state), []);
    state.rejectRelease = false;
    await back.click();
    await dialog.waitFor({ state: "detached" });
    assert.ok(state.requests.some(r => r.path === "desktop.control.release" && r.ok));
    assert.deepEqual(answers(state), [], "retrying a return to chat keeps the question pending");
    await context.close();
  }
  for (const mobile of [false, true]) {
    const label = mobile ? "mobile" : "desktop";
    // Takeover with a picture: the screenshot, its caption, the site as a fact, the three buttons; Done answers one word.
    {
      const { context, page, errors, state } = await open({ question: takeover(), mobile, captures: [snapshot({ seq: 1, attachment_id: "att-old" }), snapshot()] });
      const c = card(page, "q-take");
      await c.getByText("Enter the verification code for your account.").waitFor();
      await c.locator(".takeover-shot img").waitFor();
      assert.equal(await c.locator(".takeover-shot img").getAttribute("src"), "/api/attachments/att-snap", "the newest handover.snapshot is shown");
      assert.ok(Math.abs(await ratio(c.locator(".tb-device-screen")) - 1.6) < 0.02, "the screenshot box is 16:10");
      assert.equal(await c.locator(".takeover-caption, .takeover-hint").count(), 0, "no descriptive sub-lines");
      const text = await c.innerText();
      assert.ok(text.includes("login.example.test") && !text.includes("https://login.example.test"), "names the site as a host");
      for (const name of ["Take over", "Done", "Can't complete"]) await press(c, name).waitFor();
      if (mobile) for (const name of ["Take over", "Done", "Can't complete"]) assert.ok((await press(c, name).boundingBox()).height >= 40, `${name} is a touch target`);
      if (mobile) assert.ok((await c.locator(".tb-device").boundingBox()).width <= 340, "the device fits the card on a phone");
      assert.ok(await c.evaluate(el => el.scrollWidth <= el.clientWidth + 1), "the card does not overflow");
      await noOverflow(page);
      await press(c, "Done").click();
      await c.getByText("Handed back", { exact: true }).waitFor();
      assert.equal(await c.getByText("Bot resumed").count(), 0, "the stamp stands alone");
      assert.deepEqual(answers(state), [{ result: "done" }]);
      await c.locator(".takeover-thumb").waitFor();
      assert.equal(await c.getByRole("button").count(), 0, "a decided card has no button, the thumbnail included");
      assert.equal(await c.locator(".takeover-done-host").innerText(), "login.example.test", "the resolved row names the site");
      assert.equal(await c.locator(".tb-device").count(), 0, "no dark device once decided");
      assert.equal(await c.locator(".tb-facts").count(), 0, "facts drop away once decided");
      assert.deepEqual(errors, []);
      results.push(`${label}: takeover shows the screenshot, caption and site; Done answers one word and settles to the strip`);
      await context.close();
    }
    // No picture, a redacted one, one taken after the card, or one of another action: today's text card.
    for (const [name, captures] of [["none", []], ["redacted", [snapshot({ redacted: true })]], ["later", [snapshot({ taken_at: "2026-10-20T12:00:30Z" })]], ["other action", [snapshot({ action: "browser.snapshot" })]], ["no attachment", [snapshot({ attachment_id: "" })]]]) {
      const { context, page, errors } = await open({ question: takeover(), mobile, captures });
      const c = card(page, "q-take");
      await press(c, "Take over").waitFor();
      await page.waitForTimeout(300);
      assert.equal(await c.locator(".tb-device").count(), 0, `${name}: no device without a usable picture`);
      assert.equal(await c.getByRole("button", { name: "Take over", exact: true }).count(), 1, `${name}: one Take over`);
      await c.getByText("Enter the verification code for your account.").waitFor();
      assert.ok((await c.innerText()).includes("login.example.test"));
      await noOverflow(page);
      assert.deepEqual(errors, []);
      await context.close();
    }
    results.push(`${label}: no usable snapshot falls back to the text card`);
    {
      const { context, page, state } = await open({ question: takeover(), mobile });
      await press(card(page, "q-take"), "Can't complete").click();
      await card(page, "q-take").getByText("Not completed", { exact: true }).waitFor();
      assert.equal(await card(page, "q-take").getByText("Bot informed").count(), 0, "the stamp stands alone");
      assert.deepEqual(answers(state), [{ result: "cannot" }]);
      assert.equal(await card(page, "q-take").locator(".tb-approval-done.is-declined").count(), 1, "declined takes the danger stamp");
      results.push(`${label}: takeover Can't complete (declined)`);
      await context.close();
    }
    // A mismatched tab never exposes a desktop frame. Retrying rechecks
    // the same question, and losing control removes the live stream.
    {
      const { context, page, state, errors } = await open({ question: takeover(), mobile, captures: [snapshot()] });
      state.rejectAcquire = "handover_page_changed";
      const c = card(page, "q-take");
      await press(c, "Take over").click();
      const dialog = page.getByRole("dialog");
      await dialog.getByRole("alert").filter({ hasText: "original tab" }).waitFor();
      assert.equal(await dialog.locator("video").count(), 0);
      assert.equal(state.captures ?? 0, 0);
      assert.equal(await c.locator(".tb-device--small.is-you").count(), 0);
      assert.deepEqual(answers(state), []);
      await noOverflow(page);
      state.rejectAcquire = undefined;
      await dialog.getByRole("button", { name: "Try again", exact: true }).click();
      await dialog.locator(".remote-desktop.in-control video").waitFor({ state: "attached" });
      assert.deepEqual(state.requests.filter(r => r.path === "desktop.control.acquire" && r.ok).map(r => JSON.parse(r.body)), [{ handover_question: "q-take" }]);
      await page.evaluate(() => window.dispatchEvent(new Event("blur")));
      await dialog.locator("video").waitFor({ state: "detached" });
      await dialog.getByRole("button", { name: "Try again", exact: true }).waitFor();
      assert.ok(await dialog.getByRole("button", { name: "I’m done, continue", exact: true }).isEnabled(), "a person who already had control can finish after switching away");
      assert.deepEqual(answers(state), []);
      assert.deepEqual(errors, []);
      await context.close();
      results.push(`${label}: changed tab blocks all desktop frames, explicit retry binds, blur drops the stream`);
    }
    // Take over: the overlay, bound acquire, the switch hands back after a release, Back to chat keeps the request open.
    {
      const { context, page, state } = await open({ question: takeover(), mobile, captures: [snapshot()] });
      const c = card(page, "q-take");
      await c.locator(".takeover-shot img").waitFor();
      await press(c, "Take over").click();
      const dialog = page.getByRole("dialog");
      await dialog.waitFor();
      await noOverflow(page);
      await dialog.locator(".takeover-actions").getByRole("button", { name: "Back to chat", exact: true }).waitFor();
      await dialog.getByRole("button", { name: "I’m done, continue", exact: true }).waitFor();
      await dialog.getByRole("switch", { name: "Hand back to Bot" }).waitFor();
      await dialog.getByRole("button", { name: "Can't complete", exact: true }).waitFor();
      await page.waitForTimeout(400);
      const acquire = state.requests.find(r => r.path === "desktop.control.acquire");
      assert.ok(acquire, "dialog acquires control on open");
      assert.deepEqual(JSON.parse(acquire.body), { handover_question: "q-take" }, "acquire is bound to the open card");
      // In control: the card's device takes the person's colour and its plate, and the actions rest.
      await c.locator(".tb-device--small.is-you").waitFor();
      await c.locator(".tb-device-overlay", { hasText: "In your control" }).waitFor();
      for (const name of ["Take over", "Done", "Can't complete"]) assert.ok(await c.locator("footer.tb-approval-actions button", { hasText: name }).isDisabled(), `${name} rests while in control`);
      assert.equal(await c.locator(".takeover-hint, .takeover-status:not([role=alert])").count(), 0, "no descriptive sub-lines while in control");
      await dialog.locator(".takeover-actions").getByRole("button", { name: "Back to chat", exact: true }).click();
      await dialog.waitFor({ state: "detached" });
      assert.ok(state.requests.some(r => r.path === "desktop.control.release"), "leaving releases control");
      assert.deepEqual(answers(state), [], "leaving does not answer");
      await press(c, "Done").waitFor();
      assert.ok(await press(c, "Done").isEnabled(), "the card is waiting again");
      // Hand back by the switch: release first, then done.
      await press(c, "Take over").click();
      await page.waitForFunction(() => document.querySelector(".remote-desktop.in-control"));
      state.requests.length = 0; // only what the flip itself sends
      await page.getByRole("dialog").getByRole("switch", { name: "Hand back to Bot" }).click();
      await page.getByRole("dialog").waitFor({ state: "detached" });
      const order = state.requests.map(r => r.path);
      assert.ok(order.indexOf("desktop.control.release") >= 0 && order.indexOf("desktop.control.release") < order.findIndex(p => p.endsWith("/answer")), `release precedes answer: ${order}`);
      assert.deepEqual(answers(state), [{ result: "done" }]);
      await c.getByText("Handed back", { exact: true }).waitFor();
      results.push(`${label}: overlay binds, shows prominent completion and failure actions, the switch releases then answers done, back keeps it open`);
      await context.close();
    }
    {
      const { context, page, state } = await open({ question: takeover(), mobile, captures: [snapshot()] });
      await press(card(page, "q-take"), "Take over").click();
      const dialog = page.getByRole("dialog");
      await page.waitForFunction(() => document.querySelector(".remote-desktop.in-control"));
      state.requests.length = 0;
      await dialog.getByRole("button", { name: "Can't complete", exact: true }).click();
      await dialog.waitFor({ state: "detached" });
      const order = state.requests.map(r => r.path);
      assert.ok(order.indexOf("desktop.control.release") < order.findIndex(p => p.endsWith("/answer")), `release precedes answer: ${order}`);
      assert.deepEqual(answers(state), [{ result: "cannot" }]);
      await card(page, "q-take").getByText("Not completed", { exact: true }).waitFor();
      results.push(`${label}: overlay Can't complete answers cannot after a release`);
      await context.close();
    }
    {
      const { context, page, state } = await open({ question: takeover(), mobile, captures: [snapshot()], rejectRelease: true });
      await press(card(page, "q-take"), "Take over").click();
      const dialog = page.getByRole("dialog");
      await page.waitForFunction(() => document.querySelector(".remote-desktop.in-control"));
      const done = dialog.getByRole("button", { name: "I’m done, continue", exact: true });
      await done.click();
      await dialog.getByText("Couldn’t hand control back. Try again.", { exact: true }).waitFor();
      assert.deepEqual(answers(state), [], "a failed handback never submits done");
      assert.equal(await done.isEnabled(), true, "completion can be retried after handback fails");
      state.rejectRelease = false;
      await done.click();
      await dialog.waitFor({ state: "detached" });
      assert.deepEqual(answers(state), [{ result: "done" }]);
      const successfulRelease = state.requests.findIndex(r => r.path === "desktop.control.release" && r.ok);
      assert.ok(successfulRelease >= 0 && successfulRelease < state.requests.findIndex(r => r.path.endsWith("/answer")), "successful release precedes answer");
      results.push(`${label}: failed handback shows retry and never submits done before release succeeds`);
      await context.close();
    }
    // Connection card.
    {
      const { context, page, errors, state } = await open({ question: connection(), mobile, vmStatus: "complete" });
      const c = card(page, "q-conn");
      await c.getByText("Connect Notes so I can file the summary.").waitFor();
      assert.ok((await c.innerText()).includes("notes"));
      await c.getByRole("button", { name: "Not now", exact: true }).waitFor();
      await noOverflow(page);
      await c.getByRole("button", { name: "Connect", exact: true }).click();
      await c.getByText("Connected", { exact: true }).waitFor({ timeout: 10000 });
      const start = state.requests.find(r => r.path.endsWith("/oauth/vm/start"));
      assert.deepEqual(JSON.parse(start.body), { bot_id: "bot-synthetic" });
      assert.deepEqual(answers(state), [{ result: "connected" }]);
      assert.deepEqual(errors, []);
      results.push(`${label}: connection success via the same VM flow Settings uses`);
      await context.close();
    }
    {
      const { context, page, state } = await open({ question: connection(), mobile, vmStatus: "error" });
      const c = card(page, "q-conn");
      await c.getByRole("button", { name: "Connect", exact: true }).click();
      await c.getByRole("alert").waitFor({ timeout: 10000 });
      await c.getByRole("button", { name: "Try again", exact: true }).waitFor();
      assert.deepEqual(answers(state), [], "a retryable failure leaves the request open");
      await c.getByRole("button", { name: "Not now", exact: true }).click();
      await c.getByText("Not connected", { exact: true }).waitFor();
      assert.deepEqual(answers(state), [{ result: "declined" }]);
      results.push(`${label}: connection failure is retryable, Not now declines`);
      await context.close();
    }
    {
      const { context, page, state } = await open({ question: connection(), mobile, vm: false });
      const c = card(page, "q-conn");
      await c.getByRole("button", { name: "Connect", exact: true }).click();
      await c.getByText("Couldn't connect", { exact: true }).waitFor({ timeout: 10000 });
      assert.deepEqual(answers(state), [{ result: "failed" }], "a blocked route reports failure");
      results.push(`${label}: connection blocked route reports failure`);
      await context.close();
    }
    for (const [kind, make, text] of [["takeover", takeover, "Expired · no handover"], ["connection", connection, "Expired"]]) {
      const { context, page } = await open({ question: make({ status: "expired" }), mobile, captures: [snapshot()] });
      await card(page, make().question_id).getByText(text, { exact: true }).waitFor();
      if (kind === "takeover") { assert.equal(await card(page, "q-take").locator(".tb-stamp").count(), 0, "expiry is not a decision: no stamp"); await card(page, "q-take").locator(".takeover-thumb").waitFor(); }
      assert.equal(await card(page, make().question_id).getByRole("button").count(), 0, `${kind}: an expired card offers no buttons`);
      await context.close();
    }
    results.push(`${label}: expired cards are inert`);
  }

  // Reduced motion: the overlay opens in place, with no transform on the device.
  {
    const { context, page } = await open({ question: takeover(), captures: [snapshot()], reducedMotion: true });
    await press(card(page, "q-take"), "Take over").click();
    await page.getByRole("dialog").waitFor();
    await page.waitForTimeout(50);
    assert.equal(await page.locator(".takeover-stage").evaluate(el => el.style.transform), "", "no FLIP under reduced motion");
    results.push("reduced motion opens without a transform");
    await context.close();
  }
  // The overlay shows the card's screenshot before any live frame, never a black void.
  {
    const { context, page } = await open({ question: takeover(), captures: [snapshot()], pendingCapture: true });
    const c = card(page, "q-take");
    await c.locator(".takeover-shot img").waitFor();
    await press(c, "Take over").click();
    const still = page.locator(".takeover-sheet .takeover-still");
    await still.waitFor();
    assert.equal(await still.getAttribute("src"), "/api/attachments/att-snap", "the poster is the card's screenshot");
    assert.ok(await still.evaluate(img => img.complete && img.naturalWidth > 0), "the still is decoded");
    assert.ok(await page.locator(".takeover-sheet :is(.handover-video-pending, .handover-video-hidden)").count() === 1, "the empty video does not cover it");
    results.push("overlay shows the card screenshot before any live frame");
    await context.close();
  }
  // With motion: the device starts on the card's screenshot and ends with no transform left behind.
  {
    const { context, page } = await open({ question: takeover(), captures: [snapshot()] });
    const c = card(page, "q-take");
    await c.locator(".takeover-shot img").waitFor();
    const from = await c.locator(".tb-device-screen").boundingBox();
    await press(c, "Take over").click();
    await page.getByRole("dialog").waitFor();
    // A wait for the animation to end, not a speed check: under queue load animation frames run late.
    await page.waitForFunction(() => !document.querySelector(".takeover-stage")?.getAttribute("style")?.includes("transform"), null, { timeout: 15000 });
    const to = await page.locator(".takeover-stage .tb-device-screen").boundingBox();
    assert.ok(to.width > from.width * 1.5 && Math.abs(to.width / to.height - 1.6) < 0.02, "the screen grew to the large device");
    results.push("FLIP settles with no transform left");
    await context.close();
  }

  // Interaction cost: typing into the takeover dialog must not re-lay-out the page per key.
  {
    const { context, page, state } = await open({ question: takeover() });
    await press(card(page, "q-take"), "Take over").click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    await page.waitForFunction(() => document.querySelector(".remote-desktop.in-control"));
    const session = await context.newCDPSession(page);
    await session.send("Performance.enable");
    const metric = async name => (await session.send("Performance.getMetrics")).metrics.find(m => m.name === name).value;
    const keys = 40;
    const before = { layout: await metric("LayoutCount"), recalc: await metric("RecalcStyleCount") };
    const t0 = Date.now();
    await page.locator(".remote-keyboard-input").focus();
    for (let i = 0; i < keys; i++) await page.keyboard.press("a");
    const elapsed = Date.now() - t0;
    const layout = (await metric("LayoutCount")) - before.layout;
    const recalc = (await metric("RecalcStyleCount")) - before.recalc;
    console.log(`interaction cost: ${keys} keys, ${(elapsed / keys).toFixed(1)} ms/key, ${(layout / keys).toFixed(2)} layouts/key, ${(recalc / keys).toFixed(2)} style recalcs/key`);
    // The remote keyboard textarea resets its value per key (one layout + one style pass, as in the OAuth dialog); the card adds none.
    assert.ok(elapsed / keys <= 8, `ms per key ${elapsed / keys}`);
    assert.ok(layout / keys <= 3, `layouts per key ${layout / keys}`);
    assert.ok(recalc / keys <= 3, `style recalcs per key ${recalc / keys}`);
    await page.waitForTimeout(400);
    assert.ok(state.requests.some(r => r.path === "desktop.control.input"), "keys reach the control channel");
    assert.deepEqual(answers(state), [], "typing never produces an answer");
    results.push("interaction cost measured");
    await context.close();
  }
  console.log(`PASS ${results.length} handover card checks\n - ${results.join("\n - ")}`);
} finally {
  await browser.close();
  await server.close();
}
