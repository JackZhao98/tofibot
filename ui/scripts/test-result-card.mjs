// Result card and follow-up chips under a finished run's answer. Synthetic only: Vite dev server for the real App,
// Playwright stubs for every /api/* call.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> npm run test:result-card
// SHOTS=<dir> also writes 2x screenshots (light and dark, desktop and mobile).
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { installStubs, launch, startUi } from "./computer-window-fixture.mjs";

const { server, origin } = await startUi();
const browser = await launch();
const NOW = "2026-12-01T12:00:00Z";
const msg = (seq, role, content, extra = {}) => ({ id: `m${seq}`, conversation_id: "conv-synthetic", seq, role, kind: "", content, created_at: NOW, ...(role === "assistant" ? { sender_bot_id: "bot-synthetic", run_id: `run-${seq}` } : {}), ...extra });
const result = { outcome: "done", facts: [{ label: "Rows checked", value: "1,284" }, { label: "Mismatches", value: "3 (0.2%)" }, { label: "Report", value: "reconciliation-december.csv" }], follow_ups: ["Explain the three mismatches", "Draft a note to the desk", "Explain the three mismatches", ""] };
const results = [];

async function open({ messages, mobile = false, dark = false }) {
  const context = await browser.newContext({ viewport: mobile ? { width: 390, height: 844 } : { width: 1280, height: 900 }, deviceScaleFactor: 2, colorScheme: dark ? "dark" : "light", reducedMotion: "reduce" });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  await installStubs(page, { info: { kind: "firecracker", state: "ready" }, requests: [], messages });
  // A configured model, so the composer is enabled and can take focus.
  await page.route("**/api/config", route => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ model_configured: true, default_model: "synthetic-model", provider: "synthetic" }) }));
  await page.goto(origin + "/");
  if (mobile) await page.locator(".conversation-row").first().click();
  await page.locator(".message-bot").first().waitFor({ timeout: 20000 });
  return { context, page, errors };
}
const shot = async (page, name) => { if (process.env.SHOTS) { mkdirSync(process.env.SHOTS, { recursive: true }); await page.locator(".message-block").last().screenshot({ path: `${process.env.SHOTS}/${name}.png` }); } };

try {
  for (const mobile of [false, true]) for (const dark of [false, true]) {
    const label = `${mobile ? "mobile" : "desktop"}-${dark ? "dark" : "light"}`;
    const { context, page, errors } = await open({ messages: [msg(1, "user", "Reconcile the December fills against the broker file."), msg(2, "assistant", "Reconciliation finished. Three fills differ from the broker file.", { result })], mobile, dark });
    const tail = page.locator("[data-result-tail]");
    await tail.waitFor({ timeout: 10000 });
    // Facts: three rows, real <dl>; the duplicate and the empty chip are dropped (two chips).
    assert.equal(await tail.locator("dl.result-facts dt").count(), 3);
    assert.equal(await tail.locator(".result-chip").count(), 2);
    assert.ok((await tail.innerText()).includes("1,284"));
    // Done carries no stamp: the answer itself is the finish; the card is named for screen readers only.
    assert.equal(await tail.locator(".result-head").count(), 0, "no Done badge row");
    await tail.getByRole("group", { name: "Done" }).waitFor();
    // A chip fills the composer and sends nothing.
    let sent = 0;
    page.on("request", request => { if (request.method() === "POST" && /\/messages$/.test(new URL(request.url()).pathname)) sent++; });
    await tail.getByRole("button", { name: "Draft a note to the desk" }).click();
    await page.waitForFunction(() => document.querySelector("form.composer textarea")?.value === "Draft a note to the desk");
    await page.waitForFunction(() => document.activeElement === document.querySelector("form.composer textarea"), null, { timeout: 3000 });
    assert.equal(sent, 0, "a chip sends nothing");
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "no horizontal scroll");
    if (mobile) assert.ok((await tail.locator(".result-chip").first().boundingBox()).height >= 44, "touch target");
    await shot(page, `result-card-${label}`);
    assert.deepEqual(errors, []);
    results.push(`${label}: card, chips, fill-only`);
    await context.close();
  }
  // Chips belong to the latest message only; the receipt stays. No facts and no follow-ups: nothing is drawn.
  {
    const { context, page, errors } = await open({ messages: [msg(1, "user", "First"), msg(2, "assistant", "Answer one.", { result }), msg(3, "user", "Second"), msg(4, "assistant", "Answer two.")] });
    await page.locator("[data-result-tail]").waitFor();
    assert.equal(await page.locator("[data-result-tail] .result-chip").count(), 0, "stale chips are gone");
    assert.equal(await page.locator("[data-result-tail] dl.result-facts").count(), 1, "the receipt of the older run stays");
    assert.deepEqual(errors, []);
    results.push("older run keeps its card, loses its chips");
    await context.close();
  }
  {
    const { context, page } = await open({ messages: [msg(1, "user", "Hi"), msg(2, "assistant", "Hello.", { result: { outcome: "done" } })] });
    assert.equal(await page.locator("[data-result-tail]").count(), 0, "nothing to show, nothing drawn");
    results.push("empty result draws nothing");
    await context.close();
  }
  // One key figure: the receipt hugs it (no full-width near-empty card, no Done row).
  {
    const { context, page } = await open({ messages: [msg(1, "user", "Find the episode"), msg(2, "assistant", "It is the Egghead arc opener.", { result: { outcome: "done", facts: [{ label: "Episode", value: "1089" }] } })] });
    const card = page.locator("[data-result-tail] .result-card");
    await card.waitFor();
    const { width } = await card.boundingBox();
    assert.ok(width < 240, `one fact hugs its content (${Math.round(width)}px)`);
    await shot(page, "result-card-one-fact");
    results.push("one fact: compact receipt");
    await context.close();
  }
  // A run that stopped on a question: the stamp says so.
  {
    const { context, page } = await open({ messages: [msg(1, "user", "Go"), msg(2, "assistant", "I need the account to use.", { result: { outcome: "blocked", facts: [{ label: "Blocked on", value: "Account choice" }] } })] });
    await page.locator("[data-result-tail]").getByText("Needs you", { exact: true }).waitFor();
    results.push("blocked outcome is stamped Needs you");
    await context.close();
  }
  console.log(results.map(line => `ok  ${line}`).join("\n"));
} finally {
  await browser.close();
  await server.close();
}
