// Sidebar folders and the folder's shared-instructions page, against a mocked API. Folders: a section beside Messages that folds,
// takes chats through the row menu and by drag. The page: it opens in the main area (not a dialog), lists the project's chats newest first,
// saves the name on Enter, opens a chat, starts a new chat through the New group dialog, and on a phone covers the screen
// with a back button. Synthetic data only. Screenshots go to PROJECT_PAGE_SHOTS when set.
// Run: PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs npm run test:project-page
import assert from "node:assert/strict";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { mkdtemp, mkdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { build, preview } from "vite";
import react from "@vitejs/plugin-react";
import { cssLayerOrderPlugin } from "../cssLayerOrderPlugin.ts";

const pw = await import(process.env.PLAYWRIGHT_MODULE || "playwright");
const ui = dirname(dirname(fileURLToPath(import.meta.url)));
const outDir = await mkdtemp(join(tmpdir(), "tofi-project-page-"));
await build({ configFile: false, root: ui, plugins: [react(), cssLayerOrderPlugin()], build: { outDir, emptyOutDir: true }, logLevel: "error" });
const server = await preview({ configFile: false, root: ui, plugins: [react()], build: { outDir }, preview: { host: "127.0.0.1", port: 0 }, logLevel: "error" });
const origin = `http://127.0.0.1:${server.httpServer.address().port}`;
const browser = await pw.chromium.launch({ headless: true, ...(process.env.CHROME_EXECUTABLE ? { executablePath: process.env.CHROME_EXECUTABLE } : {}) });
const shots = process.env.PROJECT_PAGE_SHOTS;
if (shots) await mkdir(shots, { recursive: true });

const INSTANCE = "00000000-0000-4000-8000-000000000003";
const now = Date.now();
const iso = minutesAgo => new Date(now - minutesAgo * 60_000).toISOString();
const bots = [
  { id: "bot_a", name: "Synthetic Writer", instructions: "Synthetic role", model: "synthetic-model", dm_conversation_id: "dm_a", created_at: iso(9000) },
  { id: "bot_b", name: "Synthetic Analyst", instructions: "Synthetic role", model: "synthetic-model", dm_conversation_id: "dm_b", created_at: iso(9000) },
];
const msg = (id, content, minutes) => ({ id, seq: 1, role: "assistant", content, created_at: iso(minutes) });
const conversations = [
  { id: "dm_a", kind: "dm", name: "Synthetic Writer", bot_id: "bot_a", bot_ids: ["bot_a"], updated_at: iso(5), read_seq: 1, user_visible: true, last_message: msg("m1", "Synthetic direct note", 5) },
  { id: "dm_b", kind: "dm", name: "Synthetic Analyst", bot_id: "bot_b", bot_ids: ["bot_b"], updated_at: iso(50), read_seq: 1, user_visible: true, last_message: msg("m2", "Synthetic direct note", 50) },
  { id: "pc_old", kind: "group", name: "Pricing review", bot_ids: ["bot_b"], project_id: "prj_1", updated_at: iso(3000), read_seq: 1, user_visible: true, last_message: msg("m3", "The synthetic tier table is ready for a second look.", 3000) },
  { id: "pc_new", kind: "group", name: "Launch copy", bot_ids: ["bot_a", "bot_b"], project_id: "prj_1", updated_at: iso(20), read_seq: 1, user_visible: true, last_message: msg("m4", "Here is a **synthetic** draft of the announcement, with two headline options.", 20) },
];
const files = [{ id: "att_1", name: "synthetic-brief.pdf", size: 182_400, content_type: "application/pdf", created_at: iso(4000) }];

async function open({ viewport = { width: 1280, height: 820 }, dark = false, empty = false } = {}) {
  const context = await browser.newContext({ viewport, locale: "en-US", colorScheme: dark ? "dark" : "light", ...(viewport.width < 768 ? { hasTouch: true, isMobile: true } : {}) });
  await context.addInitScript(appearance => {
    try { localStorage.setItem("tofi:appearance", appearance); } catch {}
    window.EventSource = class { constructor() { this.readyState = 1; setTimeout(() => this.onopen?.(new Event("open")), 0); } addEventListener() {} removeEventListener() {} close() { this.readyState = 2; } };
  }, dark ? "dark" : "light");
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  const project = { id: "prj_1", name: "Spring launch", instructions: empty ? "" : "Write for small-business owners. Keep copy under 80 words and prefer plain verbs.", files_conversation_id: "hold_1", created_at: iso(5000), updated_at: iso(20) };
  const convs = structuredClone(empty ? conversations.filter(c => !c.project_id) : conversations);
  const patches = [], moves = [];
  const full = () => ({ ...project, conversation_ids: convs.filter(c => c.project_id === project.id).map(c => c.id), files: empty ? [] : files });
  await page.route("**/api/**", async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    const json = (body, status = 200) => route.fulfill({ status, json: body });
    if (path.endsWith("/events") || path.includes("/events/")) return route.fulfill({ status: 200, headers: { "content-type": "text/event-stream" }, body: ": synthetic\n\n" });
    if (path === "/api/server-info") return json({ service: "tofi", protocol_version: 1, instance_id: INSTANCE, auth: { mode: "none" } });
    if (path === "/api/preferences") return json({ timezone: "UTC", timezone_configured: true, show_activity: false });
    if (path === "/api/config") return json({ model_configured: true, default_model: "synthetic-model", provider: "synthetic" });
    if (path === "/api/bots") return json({ bots });
    if (path === "/api/projects") return json({ projects: [full()] });
    if (path === "/api/projects/prj_1") {
      if (request.method() === "PATCH") { const body = request.postDataJSON(); patches.push(body); Object.assign(project, body); }
      return json(full());
    }
    if (path === "/api/conversations") return json({ conversations: convs });
    if (path.startsWith("/api/conversations/") && request.method() === "PATCH") {
      const body = request.postDataJSON(); moves.push({ id: path.split("/").pop(), ...body });
      const c = convs.find(item => item.id === path.split("/").pop()); Object.assign(c, body); return json(c);
    }
    if (path.endsWith("/messages")) return json({ messages: [], drafts: [], has_more: false, event_cursor: 0 });
    if (path.endsWith("/runs")) return json({ runs: [] });
    if (path.endsWith("/memories")) return json({ memories: [] });
    if (path.endsWith("/tools")) return json({ activities: [], summaries: [], tool_count: 0, has_more: false });
    if (path.endsWith("/schedule-occurrences")) return json({ occurrences: [] });
    if (path.endsWith("/schedules")) return json({ schedules: [] });
    if (path.startsWith("/api/computer")) return json({ owner: null, waiting: [] });
    if (path === "/api/questions") return json({ questions: [] });
    if (path === "/api/mail-drafts") return json({ drafts: [] });
    return json({});
  });
  await page.goto(origin + "/b/dm_a");
  return { page, context, errors, patches, moves };
}

const shot = async (page, name) => { if (shots) await page.screenshot({ path: join(shots, `${name}.png`) }); };
const openProject = async page => {
  if ((page.viewportSize()?.width ?? 1280) < 768) { const back = page.locator(".chat-pane .mobile-back, .chat-pane [data-mobile-back]").first(); if (await back.count()) await back.click(); }
  await page.locator("[data-dnd-target='folder:prj_1'] .sidebar-folder-more").click();
  await page.getByRole("menuitem", { name: /Shared instructions and files/ }).click();
  await page.locator(".project-page").waitFor();
  await page.locator(".project-chat").first().or(page.locator(".project-page .tb-empty")).waitFor();
  await page.waitForTimeout(350);
};

// Folders in the sidebar: one level with Messages, fold on a click, take chats from the row menu and by drag.
{
  const { page, context, errors, moves } = await open();
  const folder = page.locator("[data-dnd-target='folder:prj_1']");
  const plain = page.locator("[data-dnd-target='plain']");
  await folder.waitFor();
  assert.equal(await folder.locator("[data-dnd-id]").count(), 2, "the folder's chats sit in its section, draggable");
  assert.equal(await plain.locator("[data-dnd-id='pc_new']").count(), 0, "a folder's chat is not in Messages");
  await shot(page, "folders-desktop");
  await folder.locator(".sidebar-folder-toggle").click();
  assert.equal(await folder.locator("[data-dnd-id]").count(), 0, "a folded folder hides its chats");
  assert.match(await folder.locator(".sidebar-folder-total").innerText(), /2 chats/);
  await folder.locator(".sidebar-folder-toggle").click();
  assert.equal(await folder.locator("[data-dnd-id]").count(), 2, "it unfolds again");

  // Right-click a DM → Move to folder ▸ the folder.
  await plain.locator("[data-dnd-id='dm_b']").click({ button: "right" });
  await page.getByRole("menuitem", { name: "Move to folder" }).hover();
  await page.getByRole("menuitemradio", { name: "Spring launch" }).click();
  await folder.locator("[data-dnd-id='dm_b']").waitFor();
  assert.deepEqual(moves.at(-1), { id: "dm_b", project_id: "prj_1" }, "a DM moves into the folder");
  assert.equal(await page.getByText("Copy conversation ID").count(), 0);

  // Drag a row from Messages onto the folder, then one back out to Messages.
  await page.locator("[role=menu]").waitFor({ state: "detached" }); await page.waitForTimeout(500); // the rows glide to their new places
  await page.waitForFunction(() => document.querySelector(".contact-section")?.dataset.dndReady === "1" && getComputedStyle(document.body).pointerEvents !== "none");
  const drag = async (from, to) => {
    const a = await from.boundingBox(), b = await to.boundingBox();
    await page.mouse.move(a.x + 40, a.y + a.height / 2); await page.mouse.down();
    await page.mouse.move(a.x + 40, a.y + a.height / 2 + 10, { steps: 3 });
    await page.waitForTimeout(400); const c = await to.boundingBox();
    await page.mouse.move(c.x + 60, c.y + Math.min(30, c.height / 2), { steps: 12 });
    await page.waitForTimeout(60);
    if (shots && to === folder) await shot(page, "folders-drag-over");
    assert.equal(await to.getAttribute("data-dnd-over"), "", "the target section lights up");
    await page.mouse.up();
    void b;
  };
  await drag(plain.locator("[data-dnd-id='dm_a']"), folder);
  await folder.locator("[data-dnd-id='dm_a']").waitFor();
  assert.deepEqual(moves.at(-1), { id: "dm_a", project_id: "prj_1" }, "a drop on the folder moves the chat in");
  await page.waitForTimeout(700);
  await drag(folder.locator("[data-dnd-id='pc_old']"), plain);
  await plain.locator("[data-dnd-id='pc_old']").waitFor();
  assert.deepEqual(moves.at(-1), { id: "pc_old", project_id: "" }, "a drop on Messages takes it out");
  await shot(page, "folders-after-moves");
  // Inside a folder a row is placed by hand: drag the folder's last row above its first.
  await page.waitForTimeout(700);
  const orders = [];
  page.on("request", r => { if (r.url().endsWith("/api/conversations/order") && r.method() === "PUT") orders.push(r.postDataJSON()); });
  const ids = () => folder.locator("[data-dnd-id]").evaluateAll(els => els.map(el => el.dataset.dndId));
  const before = await ids();
  assert.ok(before.length >= 2, `the folder has rows to order: ${before}`);
  const first = await folder.locator(`[data-dnd-id='${before[0]}']`).boundingBox();
  const last = await folder.locator(`[data-dnd-id='${before.at(-1)}']`).boundingBox();
  await page.mouse.move(last.x + 40, last.y + last.height / 2); await page.mouse.down();
  await page.mouse.move(last.x + 40, last.y + last.height / 2 - 10, { steps: 3 });
  await page.mouse.move(first.x + 40, first.y + 6, { steps: 12 });
  assert.equal(await folder.getAttribute("data-dnd-over"), null, "a row inside its own folder does not light the folder");
  await page.mouse.up();
  await page.waitForFunction(() => !document.querySelector("[data-dnd-dragging]"));
  const want = [before.at(-1), ...before.slice(0, -1)];
  for (let i = 0; i < 40 && !orders.length; i++) await page.waitForTimeout(50);
  assert.deepEqual(orders.at(-1)?.order, want, "the folder's new order is saved");
  assert.deepEqual(orders.at(-1)?.placed, want, "only the folder is stamped");
  assert.deepEqual(errors, []);
  await context.close();
}

// Desktop, light: the page sits in the main area, not in a dialog.
{
  const { page, context, errors, patches } = await open();
  await openProject(page);
  assert.equal(await page.locator('[role="dialog"] .project-page').count(), 0, "the project page is not a dialog");
  const box = await page.locator(".project-page").boundingBox();
  const side = await page.locator(".contact-pane").first().boundingBox();
  assert.ok(box && side && box.x >= side.x + side.width - 1, "the page sits beside the sidebar");
  assert.deepEqual(await page.locator(".project-chat-name").allInnerTexts(), ["Launch copy", "Pricing review"], "chats newest first");
  assert.match(await page.locator(".project-chat-preview").first().innerText(), /synthetic draft/, "the preview drops markdown");
  await shot(page, "desktop-light");
  await page.locator("button.project-title").click();
  const title = page.locator("input.project-title");
  await title.fill("Spring launch 2027");
  await title.press("Enter");
  await page.locator(".project-status").waitFor();
  assert.deepEqual(patches.at(-1), { name: "Spring launch 2027" }, "Enter saves the name");
  // Escape in the name field reverts and sends nothing.
  const before = patches.length;
  await page.locator("button.project-title").click();
  await page.locator("input.project-title").fill("Throwaway name");
  await page.locator("input.project-title").press("Escape");
  await page.waitForTimeout(300);
  assert.equal(patches.length, before, "Escape in the name field saves nothing");
  assert.equal(await page.locator("button.project-title").innerText(), "Spring launch 2027", "Escape puts the name back");
  assert.equal(await page.locator(".project-page").count(), 1, "Escape in the name field does not close the page");
  // The chat under the page is out of reach while the page shows.
  assert.equal(await page.locator(".chat-pane").getAttribute("inert"), "", "the chat under the page is inert");
  // An unsaved instructions edit is saved when the page closes.
  await page.locator(".project-instructions").fill("Synthetic new instructions");
  await page.locator(".project-close").click();
  await page.locator(".project-page").waitFor({ state: "detached" });
  await page.waitForTimeout(300);
  assert.deepEqual(patches.at(-1), { instructions: "Synthetic new instructions" }, "closing saves the pending edit");
  assert.equal(patches.filter(p => p.instructions === "Synthetic new instructions").length, 1, "saved once");
  // Picking the chat that sits under the page, in the sidebar, leaves the page.
  await openProject(page);
  await page.locator(".conversation-row", { hasText: "Synthetic Writer" }).first().click();
  await page.locator(".project-page").waitFor({ state: "detached" });
  await openProject(page);
  await page.locator(".project-chat", { hasText: "Launch copy" }).click();
  await page.locator(".project-page").waitFor({ state: "detached" });
  assert.match(page.url(), /pc_new/, "a chat row opens the chat");
  await openProject(page);
  await page.locator(".project-start").click();
  await page.locator(".project-page").waitFor({ state: "detached" });
  await page.getByRole("dialog").waitFor();
  assert.match(await page.getByRole("dialog").innerText(), /New chat in folder[\s\S]*Pick 1–8 Bots/, "the dialog speaks of a project chat");
  await page.keyboard.press("Escape");
  await openProject(page);
  await page.keyboard.press("Escape");
  await page.locator(".project-page").waitFor({ state: "detached" });
  assert.deepEqual(errors, [], "no page errors");
  await context.close();
}

// Desktop, dark and empty.
{
  const { page, context, errors } = await open({ dark: true, empty: true });
  await openProject(page);
  assert.equal(await page.locator(".project-page .tb-empty").count(), 1, "an empty project explains itself");
  await shot(page, "desktop-dark-empty");
  assert.deepEqual(errors, []);
  await context.close();
}
{
  const { page, context } = await open({ dark: true });
  await openProject(page);
  await shot(page, "desktop-dark");
  await context.close();
}

// Tablet width: the page and the chat share one row (the chat is not pushed below it).
{
  const { page, context } = await open({ viewport: { width: 800, height: 600 } });
  await openProject(page);
  const pageBox = await page.locator(".project-page").boundingBox();
  const chatBox = await page.locator(".chat-pane").boundingBox();
  assert.ok(pageBox && pageBox.y + pageBox.height >= 598 && pageBox.height > 500, "the page reaches the bottom at 800 px");
  assert.ok(chatBox && Math.abs(chatBox.y - pageBox.y) < 2, "the chat sits under the page, not below it");
  await shot(page, "tablet");
  await context.close();
}

// Phone: the page covers the screen and has a back button.
{
  const { page, context, errors } = await open({ viewport: { width: 390, height: 844 } });
  await page.goto(origin + "/");
  await openProject(page);
  const box = await page.locator(".project-page").boundingBox();
  assert.ok(box && box.x <= 1 && box.width >= 389, "the page covers the phone screen");
  assert.ok(await page.locator(".project-back").isVisible(), "a back button on the phone");
  const scroll = await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);
  assert.ok(scroll, "no sideways scroll");
  await shot(page, "phone");
  await page.locator(".project-back").click();
  await page.locator(".project-page").waitFor({ state: "detached" });
  assert.deepEqual(errors, []);
  await context.close();
}

await browser.close();
server.httpServer.close();
console.log("project-page: PASS");
