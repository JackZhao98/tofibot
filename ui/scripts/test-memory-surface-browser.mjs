// The Memory page (every memory by Bot, scope, source, edit / re-scope / delete) and the chat's memory marker with Undo.
// Synthetic data only. Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> node scripts/test-memory-surface-browser.mjs   (SHOT_DIR writes 2x screenshots)
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { installStubs, launch, startUi, ui } from "./computer-window-fixture.mjs";
import { BOT, BOT2, DM, DM2, GROUP, NOW } from "./widgets-fixture.mjs";

const shots = process.env.SHOT_DIR;
if (shots) mkdirSync(shots, { recursive: true });
const { server, origin } = await startUi();
const browser = await launch();
const errors = [];

const mem = (id, over) => ({ id, title: id, description: `About ${id}`, content: `Content of ${id}`, conversation_id: DM.id, bot_id: BOT.id, revision: 1, created_at: NOW, updated_at: NOW, scope: "bot", ...over });
const entry = (id, over) => ({ ...mem(id, over), bot_name: BOT.name, origin: "bot_stated", ...over });
const message = (n, role, content, extra = {}) => ({ id: `msg-${n}`, conversation_id: DM.id, seq: n, role, content, created_at: `2026-10-26T11:0${n}:00Z`, sender_bot_id: role === "assistant" ? BOT.id : undefined, ...extra });
const saved = mem("mem-metric", { title: "Prefers metric units", description: "Uses kg and km in every answer.", source_run_id: "run-1", source_message_id: "msg-1" });
const entries = [
  entry("mem-metric", { title: "Prefers metric units", description: "Uses kg and km in every answer.", source_message_id: "msg-1", source_run_id: "run-1", source_excerpt: "Please always use metric units", source_at: NOW }),
  entry("mem-owner", { title: "Works in the evening", description: "Replies can wait until after 6pm.", origin: "user" }),
  entry("mem-atlas", { title: "Budget cap", description: "Trips stay under 2000.", conversation_id: DM2.id, bot_id: BOT2.id, bot_name: BOT2.name, origin: "bot_inferred" }),
  entry("mem-shared", { title: "Lives in Lisbon", description: "Timezone is Europe/Lisbon.", scope: "shared", source_message_id: "msg-9", source_excerpt: "I just moved to Lisbon", source_at: NOW }),
  entry("mem-group", { title: "Launch is on Friday", description: "Ship by end of day.", scope: "group", conversation_id: GROUP.id, bot_id: "", bot_name: "", conversation_name: GROUP.name, conversation_kind: "group" }),
];

async function open(width = 1440, theme = "light", ownSettings = false) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, deviceScaleFactor: 2, colorScheme: theme });
  const page = await context.newPage();
  page.on("pageerror", error => errors.push(error.message));
  const state = { info: { kind: "firecracker", state: "ready" }, capture: "image", messages: [], conversation: DM, requests: [], calls: [], entries: entries.map(item => ({ ...item })), convMemories: [{ ...saved }] };
  if (ownSettings) state.convMemories = state.entries;
  await installStubs(page, state);
  await page.route("**/api/**", async route => {
    const url = new URL(route.request().url()); const p = url.pathname; const method = route.request().method();
    const json = (body, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    if (p === "/api/bots") return json({ bots: [BOT, BOT2] });
    if (p === "/api/conversations") return json({ conversations: [DM, GROUP, DM2] });
    if (p === "/api/memories") return json({ memories: state.entries });
    const one = p.match(/^\/api\/memories\/([^/]+)$/);
    if (one) {
      state.calls.push(`${method} ${one[1]} ${route.request().postData() ?? ""}`.trim());
      if (method === "DELETE") { state.entries = state.entries.filter(item => item.id !== one[1]); state.convMemories = state.convMemories.filter(item => item.id !== one[1]); return route.fulfill({ status: 204 }); }
      if (method === "PATCH") { const patch = JSON.parse(route.request().postData()); const item = state.entries.find(candidate => candidate.id === one[1]); Object.assign(item, patch, { revision: item.revision + 1 }); return json(item); }
    }
    if (p === `/api/conversations/${DM.id}/memories`) return json({ memories: state.convMemories });
    if (p === `/api/conversations/${DM.id}/messages`) return json({ messages: [message(1, "user", "Please always use metric units"), message(2, "assistant", "Noted, I will use metric units from now on.", { run_id: "run-1" })], has_more: false, event_cursor: 0 });
    if (p === `/api/conversations/${DM.id}/runs`) return json({ runs: [{ id: "run-1", conversation_id: DM.id, bot_id: BOT.id, status: "completed", trigger_message_id: "msg-1", created_at: NOW, updated_at: NOW, final_origin: "" }], has_more: false });
    return route.fallback();
  });
  await page.goto(origin + (ownSettings ? `/b/${BOT.id}/settings#memory` : "/"));
  await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
  if (width < 700 && !ownSettings) await page.locator(".conversation-row").first().click();
  await page.locator(".chat-header").waitFor();
  await page.waitForTimeout(700);
  return { context, page, state };
}
const shot = async (page, name) => { if (shots) await page.screenshot({ path: resolve(shots, `${name}.png`) }); };

// 1. The marker: one line under the reply, Undo deletes, the line stays and says so.
{
  const { context, page, state } = await open();
  const marker = page.locator(".memory-marker");
  await marker.waitFor();
  assert.match(await marker.innerText(), /Remembered: Prefers metric units/);
  assert.match(await marker.innerText(), /This Bot only/);
  await shot(page, "marker-saved");
  await marker.getByRole("button", { name: /^Undo/ }).click();
  await page.locator(".memory-marker", { hasText: "Undone" }).waitFor();
  assert.ok(state.calls.includes("DELETE mem-metric"), "undo deletes the memory");
  await shot(page, "marker-undone");
  await context.close();
}

// 2. The page: grouped by Bot, Shared, group; source link; re-scope; delete; edit.
{
  const { context, page, state } = await open();
  await page.locator(".sidebar-account-identity").click();
  await page.getByRole("menuitem", { name: "Memory" }).or(page.locator(".sidebar-account-menu button", { hasText: "Memory" })).first().click();
  await page.locator(".memories-page .memories-section").first().waitFor();
  const heads = await page.locator(".memories-section-head").allInnerTexts();
  assert.deepEqual(heads.map(text => text.split("\n")[0]), ["Atlas", "Mochi", "Shared across Bots", "Launch crew"]);
  assert.equal(await page.locator(".memories-page .memory-card").count(), 5);
  assert.match(await page.locator(".memories-page").innerText(), /I just moved to Lisbon|From a conversation/);
  await shot(page, "page-light");
  // scope filter
  await page.locator(".memories-toolbar .tb-select").click();
  await page.locator(".tb-select-item[data-value=shared]").click();
  assert.equal(await page.locator(".memories-page .memory-card").count(), 1);
  await page.locator(".memories-toolbar .tb-select").click();
  await page.locator(".tb-select-item[data-value=all]").click();
  // re-scope a Bot memory to shared
  const card = page.locator(".memory-card", { hasText: "Works in the evening" });
  await card.locator(".tb-select").scrollIntoViewIfNeeded();
  await card.locator(".tb-select").click();
  await page.locator(".tb-select-item[data-value=shared]").click();
  await page.waitForFunction(() => [...document.querySelectorAll(".memory-card")].some(c => c.textContent.includes("Works in the evening") && c.querySelector(".tb-tag, [class*=tag]")?.textContent.includes("Shared across Bots")));
  assert.ok(state.calls.some(call => call.startsWith("PATCH mem-owner") && call.includes('"scope":"shared"')), state.calls.join("|"));
  // edit
  await page.locator(".memory-card", { hasText: "Budget cap" }).getByRole("button", { name: "Edit" }).click();
  await page.locator(".memory-edit textarea").nth(1).fill("Trips stay under 2500.");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.waitForFunction(() => !document.querySelector(".memory-edit"));
  assert.ok(state.calls.some(call => call.startsWith("PATCH mem-atlas") && call.includes("2500")), state.calls.join("|"));
  // delete asks first
  await page.locator(".memory-card", { hasText: "Launch is on Friday" }).locator(".danger-link").click();
  await page.locator(".confirm-dialog button").last().click();
  await page.waitForFunction(() => ![...document.querySelectorAll(".memory-card")].some(c => c.textContent.includes("Launch is on Friday")));
  assert.ok(state.calls.includes("DELETE mem-group"));
  await shot(page, "page-after");
  await context.close();
}

// 3. Dark theme: the same page, still readable.
{
  const { context, page } = await open(1440, "dark");
  await page.locator(".sidebar-account-identity").click();
  await page.locator(".sidebar-account-menu button", { hasText: "Memory" }).first().click();
  await page.locator(".memories-page .memories-section").first().waitFor();
  await shot(page, "page-dark");
  await context.close();
}
// 4. Bot settings use the active Bot's own records even if the snapshot also carries shared or unrelated ones.
for (const width of [1440, 390]) {
  const { context, page, state } = await open(width, "light", true);
  page.setDefaultTimeout(6000);
  const panel = page.locator(".bs-section[data-section=memory] .memory-panel");
  await panel.locator(".memory-title").first().waitFor();
  assert.deepEqual(await panel.locator(".memory-title").allTextContents(), ["Prefers metric units", "Works in the evening"]);
  await shot(page, "bot-memory-" + width);
  const card = panel.locator(".memory-card").first();
  await card.getByRole("button", { name: "Edit", exact: true }).click();
  const content = card.getByLabel("Edit memory", { exact: true });
  await content.fill("Use kilograms for every weight.");
  await card.getByRole("button", { name: "Save", exact: true }).click();
  await card.getByRole("button", { name: /Earlier versions/ }).click();
  assert.equal(state.calls.length, 1);
  assert.deepEqual(JSON.parse(state.calls[0].slice("PATCH mem-metric ".length)), {
    content: "Use kilograms for every weight.", expected: { content: saved.content },
  });
  await card.getByRole("button", { name: "Restore as draft" }).click();
  assert.equal(await content.inputValue(), saved.content);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Keep editing" }).click();
  assert.equal(await content.inputValue(), saved.content);
  assert.equal(state.calls.length, 1, "restoring and keeping a draft does not publish it");
  await card.getByRole("button", { name: "Cancel" }).click();
  await card.getByRole("button", { name: "View full memory" }).click();
  await card.getByRole("button", { name: "From a conversation" }).click();
  await page.locator(".bot-settings").waitFor({ state: "detached" });
  await context.close();
}
await browser.close(); server.close();
assert.deepEqual(errors, []);
console.log("memory surface: ok");
