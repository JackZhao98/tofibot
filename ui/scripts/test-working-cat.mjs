// The header cat at work, in the browser build:
//  - while a step runs in a Bot's own chat, the header shows the working animation (a drawn canvas) in place of the still cat,
//    keeps the accessible name, and the step picks the clip (a web search: the loupe);
//  - once the run is over, or with reduced motion, the still cat is back and no canvas is mounted;
//  - group headers keep their still faces.
// Synthetic data. Run: PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs npm run test:working-cat
// WORKING_CAT_SHOTS=<dir> saves 2x header screenshots for review.
import assert from "node:assert/strict";
import { viteCacheDir } from "./lib/vite-cache.mjs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import react from "@vitejs/plugin-react";

const pw = await import(process.env.PLAYWRIGHT_MODULE || "playwright");
const ui = dirname(dirname(fileURLToPath(import.meta.url)));
const server = await createServer({ cacheDir: viteCacheDir(), configFile: false, root: ui, plugins: [react()], server: { host: "127.0.0.1", port: 0, hmr: false }, logLevel: "error" });
await server.listen();
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
const browser = await pw.chromium.launch({ headless: true, args: ["--use-angle=swiftshader", "--enable-unsafe-swiftshader"], ...(process.env.CHROME_EXECUTABLE ? { executablePath: process.env.CHROME_EXECUTABLE } : {}) });
const shots = process.env.WORKING_CAT_SHOTS;

const iso = seconds => new Date(Date.parse("2026-12-14T10:00:00Z") + seconds * 1000).toISOString();
const bots = [{ id: "bot_a", name: "Ledger Cat", instructions: "", model: "synthetic-model", reasoning_effort: "medium", dm_conversation_id: "dm_a", created_at: iso(0) },
  { id: "bot_b", name: "Simile Cat", instructions: "", model: "synthetic-model", reasoning_effort: "medium", dm_conversation_id: "dm_b", created_at: iso(0) }];
const dm = { id: "dm_a", kind: "dm", name: "Ledger Cat", bot_id: "bot_a", bot_ids: ["bot_a"], updated_at: iso(0), read_seq: 99, user_visible: true };
const group = { id: "grp_1", kind: "group", name: "Synthetic Group", bot_ids: ["bot_a", "bot_b"], updated_at: iso(0), read_seq: 99, user_visible: true };
const message = { id: "m1", conversation_id: "dm_a", seq: 1, role: "user", content: "Find the Friday booking.", created_at: iso(1) };
const run = (conversation, status) => ({ id: `run_${conversation}`, conversation_id: conversation, bot_id: "bot_a", status, model: "synthetic-model", origin_conversation_id: conversation, trigger_message_id: "m1", queue_seq: 1, created_at: iso(2), updated_at: iso(3) });
const step = (conversation, name, status) => ({ id: 1, conversation_id: conversation, bot_id: "bot_a", run_id: `run_${conversation}`, call_id: "c1", name, arguments: "{}", result: "", status, truncated: false, started_at: iso(3), updated_at: iso(3) });

async function open({ path = "/b/bot_a", status = "running", tool = "web_search", motion = "no-preference", width = 1180, noWebGL = false } = {}) {
  const context = await browser.newContext({ viewport: { width, height: 760 }, deviceScaleFactor: 2, locale: "en-US", reducedMotion: motion });
  await context.addInitScript(() => {
    try { localStorage.setItem("tofi:appearance", "light"); } catch {}
    window.EventSource = class { constructor() { this.listeners = {}; setTimeout(() => this.onopen?.(), 0); } addEventListener() {} close() {} };
  });
  if (noWebGL) await context.addInitScript(() => { const get = HTMLCanvasElement.prototype.getContext; HTMLCanvasElement.prototype.getContext = function (kind, ...rest) { return /webgl/.test(kind) ? null : get.call(this, kind, ...rest); }; });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  if (noWebGL) page.on("console", message => {
    if (message.type() === "error" && /WebGL/i.test(message.text())) errors.push(message.text());
  });
  const conversation = path.startsWith("/g/") ? "grp_1" : "dm_a";
  await page.route("**/api/**", route => {
    const url = new URL(route.request().url()), p = url.pathname;
    const json = body => route.fulfill({ status: 200, json: body });
    if (p.endsWith("/events") || p.includes("/events/")) return route.fulfill({ status: 200, headers: { "content-type": "text/event-stream" }, body: ": synthetic\n\n" });
    if (p === "/api/server-info") return json({ service: "tofi", protocol_version: 1, instance_id: "00000000-0000-4000-8000-000000000001", auth: { mode: "none" } });
    if (p === "/api/preferences") return json({ timezone: "UTC", timezone_configured: true, show_activity: false });
    if (p === "/api/config") return json({ model_configured: true, default_model: "synthetic-model", provider: "synthetic" });
    if (p === "/api/bots") return json({ bots });
    if (p === "/api/conversations") return json({ conversations: [dm, group] });
    if (p.endsWith("/messages")) return json({ messages: [{ ...message, conversation_id: conversation }], drafts: [], has_more: false, event_cursor: 0 });
    if (p.endsWith("/runs")) return json({ runs: [run(conversation, status)] });
    if (p.endsWith("/tools")) return json(url.searchParams.has("run_ids") ? { summaries: [] } : { activities: status === "running" ? [step(conversation, tool, "running")] : [], summaries: [], tool_count: 1, has_more: false });
    if (p.endsWith("/memories")) return json({ memories: [] });
    if (p.endsWith("/schedule-occurrences")) return json({ occurrences: [] });
    if (p.endsWith("/schedules")) return json({ schedules: [] });
    if (p.startsWith("/api/computer")) return json({ owner: null, waiting: [] });
    if (p === "/api/questions") return json({ questions: [] });
    if (p === "/api/mail-drafts") return json({ drafts: [] });
    return json({});
  });
  await page.goto(origin + path);
  await page.locator(".tb-chathead").first().waitFor();
  await page.waitForTimeout(800);
  return { page, context, errors };
}

/** How much of the stage is drawn (alpha > 0), as a share of its pixels. */
const inked = page => page.locator(".tb-chathead-working-stage").evaluate(canvas => {
  const { data } = canvas.getContext("2d").getImageData(0, 0, canvas.width, canvas.height);
  let on = 0;
  for (let i = 3; i < data.length; i += 4) if (data[i] > 0) on += 1;
  return on / (data.length / 4);
});

const failures = [];
const check = async (name, body) => {
  try { await body(); console.log(`ok - ${name}`); }
  catch (error) { failures.push(name); console.log(`not ok - ${name}\n    ${String(error.message).split("\n").slice(0, 8).join("\n    ")}`); }
};

await check("a running step shows the cat at work, drawn and named", async () => {
  const { page, context, errors } = await open();
  const working = page.locator(".tb-chathead-working.is-ready");
  await working.waitFor({ timeout: 15000 });
  assert.equal(await working.getAttribute("aria-label"), "Ledger Cat, Working");
  assert.equal(await page.locator(".tb-chathead-working .tb-botavatar").count(), 0, "the still cat goes once the animation is drawn");
  const first = await inked(page);
  assert.ok(first > 0.08 && first < 0.8, `stage drawn: ${first}`);
  const a = await page.locator(".tb-chathead-working-stage").evaluate(c => c.toDataURL());
  await page.waitForTimeout(400);
  const b = await page.locator(".tb-chathead-working-stage").evaluate(c => c.toDataURL());
  assert.notEqual(a, b, "the stage moves");
  if (shots) {
    await page.locator(".tb-chathead").first().screenshot({ path: join(shots, "working-cat-find.png") });
    for (const [tool, clip] of [["shell_exec", "type"], ["write_file", "write"], ["send_message", "rush"]]) {
      const other = await open({ tool });
      await other.page.locator(".tb-chathead-working.is-ready").waitFor({ timeout: 15000 });
      await other.page.waitForTimeout(500);
      await other.page.locator(".tb-chathead").first().screenshot({ path: join(shots, `working-cat-${clip}.png`) });
      await other.context.close();
    }
    const narrow = await open({ width: 390 });
    await narrow.page.locator(".tb-chathead-working.is-ready").waitFor({ timeout: 15000 });
    await narrow.page.screenshot({ path: join(shots, "working-cat-narrow.png"), clip: { x: 0, y: 0, width: 390, height: 120 } });
    await narrow.context.close();
  }
  assert.deepEqual(errors, []);
  await context.close();
});

await check("a finished run and reduced motion keep the still cat", async () => {
  for (const options of [{ status: "done" }, { motion: "reduce" }]) {
    const { page, context, errors } = await open(options);
    await page.waitForTimeout(600);
    assert.equal(await page.locator(".tb-chathead-working-stage").count(), 0, JSON.stringify(options));
    assert.equal(await page.locator(".tb-chathead-face .tb-botavatar").count(), 1);
    if (shots && options.status) await page.locator(".tb-chathead").first().screenshot({ path: join(shots, "working-cat-still.png") });
    assert.deepEqual(errors, []);
    await context.close();
  }
});

await check("without WebGL the still cat stays", async () => {
  const { page, context, errors } = await open({ noWebGL: true });
  await page.waitForTimeout(1500);
  assert.equal(await page.locator(".tb-chathead-working-stage").count(), 0);
  assert.equal(await page.locator(".tb-chathead-face .tb-botavatar.is-working").count(), 1);
  assert.deepEqual(errors, []);
  await context.close();
});

await check("the running step picks the clip", async () => {
  const { page, context } = await open({ status: "done" });
  const clips = await page.evaluate(async () => {
    const { workingClip } = await import("/src/chat/WorkingCat.tsx");
    const of = (name, args = "{}") => workingClip({ name, arguments: args });
    return [of("web_search"), of("computer_browser"), of("read_file"), of("write_file"), of("publish_artifact"), of("send_message"), of("handoff_to_bot"), of("shell_exec"), of("call_mcp_tool", '{"name":"mcp_notion__update-page"}')];
  });
  assert.deepEqual(clips, ["find", "find", "find", "write", "write", "rush", "rush", "type", "type"]);
  await context.close();
});

await check("group headers keep still faces", async () => {
  const { page, context } = await open({ path: "/g/grp_1" });
  assert.equal(await page.locator(".tb-chathead-working").count(), 0);
  assert.ok(await page.locator(".tb-chathead-face .tb-botavatar").count() >= 2);
  await context.close();
});

await browser.close();
await server.close();
if (failures.length) { console.log(`${failures.length} failed`); process.exit(1); }
