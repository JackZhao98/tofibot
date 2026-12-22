// The open-takeover banner pinned under the chat header. Synthetic only: Vite dev server for the real App,
// Playwright stubs for every /api/* call.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> npm run test:takeover-banner
// SHOTS=<dir> also writes 2x screenshots (light and dark, desktop and mobile).
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { installStubs, launch, startUi } from "./computer-window-fixture.mjs";

const { server, origin } = await startUi();
const browser = await launch();
const NOW = "2026-12-01T12:00:00Z";
const take = (extra = {}) => ({ question_id: "q_take", conversation_id: "conv-synthetic", bot_id: "bot-synthetic", run_id: "run-2", question_type: "takeover", question: "The site shows a human check before the page loads. Complete it, then hand back.", source_url: "https://wiki.example.test/check", status: "pending", created_at: NOW, expires_at: "2099-01-01T00:00:00Z", ...extra });
const first = { id: "m1", conversation_id: "conv-synthetic", seq: 1, role: "user", kind: "", content: "Look up the latest chapter.", created_at: NOW };
// Later chatter pushes the takeover card above the fold, where the banner takes over the call-out.
const later = Array.from({ length: 24 }, (_, i) => ({ id: `m${i + 2}`, conversation_id: "conv-synthetic", seq: i + 2, role: "user", kind: "", content: `Follow-up note ${i + 1}.`, created_at: new Date(Date.parse(NOW) + (i + 1) * 60000).toISOString() }));
const messages = [first, ...later];
const results = [];

async function open({ questions, mobile = false, dark = false, list = messages, canCompose = false }) {
  const context = await browser.newContext({ viewport: mobile ? { width: 390, height: 844 } : { width: 1280, height: 900 }, deviceScaleFactor: 2, colorScheme: dark ? "dark" : "light", reducedMotion: "reduce" });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const state = { info: { kind: "firecracker", state: "ready" }, requests: [], messages: list, questions, answers: [] };
  await installStubs(page, state);
  if (canCompose) await page.route("**/api/config", route => route.fulfill({ json: { model_configured: true, default_model: "synthetic", provider: "synthetic" } }));
  await page.goto(origin + "/");
  if (mobile) await page.locator(".conversation-row").first().click();
  await page.locator(".message-user").first().waitFor({ timeout: 20000 });
  return { context, page, errors, state };
}

try {
  for (const [label, mobile, dark] of [["desktop-light", false, false], ["desktop-dark", false, true], ["mobile-light", true, false]]) {
    const { context, page, errors, state } = await open({ questions: [take()], mobile, dark });
    const banner = page.locator(".takeover-banner-slot .takeover-banner");
    await banner.waitFor({ timeout: 10000 });
    assert.ok((await banner.innerText()).includes("Mochi needs you on its computer"));
    assert.ok((await banner.innerText()).includes("wiki.example.test"));
    if (process.env.SHOTS) { mkdirSync(process.env.SHOTS, { recursive: true }); await page.screenshot({ path: `${process.env.SHOTS}/takeover-banner-${label}.png`, clip: { x: 0, y: 0, width: mobile ? 390 : 1280, height: mobile ? 700 : 600 } }); }
    // Pinned under the header: it stays put when the conversation scrolls.
    const header = await page.locator(".chat-header").first().boundingBox();
    const box = await banner.boundingBox();
    assert.ok(box.y >= header.y + header.height - 1, "below the header");
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "no horizontal scroll");
    // Same edges as the conversation column under it.
    const column = await page.locator(".message-list").first().boundingBox();
    assert.ok(Math.abs(box.x - column.x) <= 1 && Math.abs(box.x + box.width - (column.x + column.width)) <= 1, `banner ${Math.round(box.x)}..${Math.round(box.x + box.width)} vs column ${Math.round(column.x)}..${Math.round(column.x + column.width)}`);
    // Scrolled back to the card: the card is the ask, the banner steps aside (never both at once).
    const card = page.locator('[data-question-id="q_take"]');
    await card.locator(".tb-approval-actions").waitFor();
    await page.evaluate(() => document.fonts.ready);
    await card.scrollIntoViewIfNeeded();
    await page.waitForFunction(() => !document.querySelector(".takeover-banner-slot"), null, { timeout: 5000 });
    await page.locator(".message-scroll").evaluate(el => { el.scrollTop = el.scrollHeight; });
    await banner.waitFor({ timeout: 5000 });
    // Cannot answers the card; the banner leaves with the open request.
    await banner.getByRole("button", { name: "Can't complete" }).click();
    await page.waitForFunction(() => !document.querySelector(".takeover-banner-slot"), null, { timeout: 5000 });
    assert.deepEqual(state.answers.map(a => a.body), [{ result: "cannot" }]);
    assert.deepEqual(errors, []);
    results.push(`${label}: pinned banner, answers Cannot, leaves`);
    await context.close();
  }
  // A new request in the foreground gets one explicit invitation. The
  // computer stays untouched until the person chooses to take over.
  {
    const { context, page, errors, state } = await open({ questions: [], list: [first], canCompose: true });
    await page.bringToFront();
    const refresh = async () => {
      const response = page.waitForResponse(r => new URL(r.url()).pathname === "/api/questions");
      await page.evaluate(() => window.dispatchEvent(new Event("focus")));
      await response;
    };
    await refresh();
    await page.locator(".composer textarea").first().focus();
    state.questions = [take()];
    await refresh();
    const request = page.locator(".takeover-request");
    await request.waitFor({ timeout: 8000 });
    assert.match(await request.innerText(), /wiki\.example\.test/);
    assert.equal(await page.locator(".takeover-sheet").count(), 0);
    assert.equal(state.requests.some(path => path.endsWith("/actions")), false);
    await request.getByRole("button", { name: "Back to chat" }).click();
    await refresh();
    await request.waitFor({ state: "hidden" });
    assert.equal(state.answers.length, 0);
    assert.deepEqual(errors, []);
    const composer = page.locator(".composer textarea").first();
    await composer.fill("draft");
    state.questions = [take({ question_id: "q_typing" })];
    await refresh();
    await page.locator('[data-question-id="q_typing"]').first().waitFor();
    assert.equal(await request.count(), 0, "a new request never interrupts typing");
    assert.equal(await composer.inputValue(), "draft");
    results.push("foreground arrival asks once without taking control or interrupting typing");
    await context.close();
  }
  // Done hands back from the banner: the card is answered "done" and the banner leaves.
  {
    const { context, page, errors, state } = await open({ questions: [take()] });
    const banner = page.locator(".takeover-banner-slot .takeover-banner");
    await banner.getByRole("button", { name: "Done", exact: true }).click();
    await page.waitForFunction(() => !document.querySelector(".takeover-banner-slot"), null, { timeout: 5000 });
    assert.deepEqual(state.answers.map(a => a.body), [{ result: "done" }]);
    assert.deepEqual(errors, []);
    results.push("Done hands back and leaves");
    await context.close();
  }
  // Card on screen from the start: no banner.
  {
    const { context, page } = await open({ questions: [take()], list: [first] });
    await page.locator(`[data-question-id="q_take"]`).waitFor();
    await page.waitForTimeout(500);
    assert.equal(await page.locator(".takeover-banner").count(), 0, "card in view: no banner");
    assert.equal(await page.locator(".takeover-request").count(), 0, "history does not prompt");
    results.push("card in view: no duplicate banner");
    await context.close();
  }
  // Answered or expired requests draw no banner.
  {
    const { context, page } = await open({ questions: [take({ status: "answered", answer: "done" })] });
    await page.waitForTimeout(500);
    assert.equal(await page.locator(".takeover-banner").count(), 0);
    results.push("answered takeover: no banner");
    await context.close();
  }
  console.log(results.map(line => `ok  ${line}`).join("\n"));
} finally {
  await browser.close();
  await server.close();
}
