// Screenshots of Settings > General on the Mac app (bridge stubbed, lights drawn) and on the web, same width, for layout review.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> node scripts/shot-settings-center.mjs   (SHOT_DIR, WIDTHS=1400,1100, TAG)
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { installStubs, launch, startUi, ui } from "./computer-window-fixture.mjs";

const out = process.env.SHOT_DIR || resolve(ui, "../artifacts/settings-center");
mkdirSync(out, { recursive: true });
const widths = (process.env.WIDTHS || "1400,1100").split(",").map(Number);
const tag = process.env.TAG || "now";
const { server, origin } = await startUi();
const browser = await launch();
const errors = [];
for (const mac of [true, false]) for (const width of widths) {
  const context = await browser.newContext({ viewport: { width, height: 820 }, deviceScaleFactor: 2, colorScheme: "dark" });
  const page = await context.newPage();
  page.on("pageerror", error => errors.push(error.message));
  await installStubs(page, { info: { kind: "firecracker", state: "hibernated" }, messages: [], conversation: undefined });
  if (mac) await page.addInitScript(() => {
    const off = () => () => {};
    window.tofiDesktop = { platform: "darwin", themePreference: "dark", onCommand: off, onWindowState: off, onFlushState: off, appearance: async () => {},
      getPermissionStatus: async () => ({ supported: true }), readWorkspaceState: async () => ({}), writeWorkspaceState: async () => {}, remoteInputFocus: () => {}, startAccessibilityDrag: () => {} };
    addEventListener("DOMContentLoaded", () => { const d = document.createElement("div"); d.style.cssText = "position:fixed;left:22px;top:18px;display:flex;gap:8px;z-index:2147483647;pointer-events:none";
      for (const c of ["#ff5f57", "#febc2e", "#28c840"]) { const i = document.createElement("i"); i.style.cssText = "display:block;width:12px;height:12px;border-radius:50%;background:" + c; d.append(i); } document.body.append(d); });
  });
  if (process.env.USAGE) {
    const row = (bot, input, output, requests, usd) => ({ bot_id: bot, bot_name: "Milo", input_tokens: input, output_tokens: output, requests, equivalent_usd: usd, unpriced_requests: 0 });
    const periods = { "24h": [row("bot-synthetic", 120403, 1197, 9, 0.18)], "7d": [row("bot-synthetic", 1276403, 4197, 49, 1.18)], "30d": [row("bot-synthetic", 11276403, 41197, 491, 11.18)] };
    const review = { "24h": [], "7d": [row("bot-synthetic", 1511, 328, 1, 0.004)], "30d": [row("bot-synthetic", 1511, 328, 1, 0.004)] };
    await page.route(/\/api\/usage$/, route => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ contexts: [], agents: [{ bot_id: "bot-synthetic", bot_name: "Milo", runs: 49 }], periods, review_periods: review, calls: [], price_source: "", price_as_of: "", note: "" }) }));
    await page.goto(origin + "/settings/usage");
    await page.locator(".usage-summary").scrollIntoViewIfNeeded();
    await page.waitForTimeout(2600);
    await page.screenshot({ path: resolve(out, `${tag}-usage-${mac ? "mac" : "web"}-${width}@2x.png`), fullPage: false });
    await context.close();
    continue;
  }
  await page.goto(origin + "/settings/general");
  if (process.env.MEMORY) {
    const memories = [
      { id: "m1", bot_id: "bot-synthetic", scope: "bot", title: "Pillow preference and budget", description: "Prefers a high, springy, hotel-style pillow; budget under 200 dollars.", content: "Prefers a high, springy, hotel-style pillow.\nBudget: under 200 dollars.", revision: 1, created_at: "2026-12-10T10:00:00Z", updated_at: "2026-12-10T10:00:00Z" },
      { id: "m2", bot_id: "bot-synthetic", scope: "shared", title: "Morning brief time", description: "Wants the daily brief at 8:00 Pacific, short, calendar first.", content: "Daily brief at 08:00 America/Los_Angeles. Calendar first, then mail.", revision: 2, created_at: "2026-12-11T10:00:00Z", updated_at: "2026-12-12T10:00:00Z" },
    ];
    await page.route(/\/memories(\?|$)/, route => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ memories }) }));
    await page.goto(origin + "/");
    await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
    await page.getByRole("button", { name: "More actions" }).click();
    await page.getByRole("menuitem", { name: "This Bot's memory", exact: true }).click();
    await page.getByRole("button", { name: "Add memory", exact: true }).waitFor();
    await page.waitForTimeout(700);
    await page.screenshot({ path: resolve(out, `${tag}-memory-${mac ? "mac" : "web"}-${width}@2x.png`) });
    await page.getByRole("button", { name: "Add memory", exact: true }).click();
    await page.waitForTimeout(400);
    await page.screenshot({ path: resolve(out, `${tag}-memory-add-${mac ? "mac" : "web"}-${width}@2x.png`) });
    await context.close(); continue;
  }
  if (process.env.CHAT) {
    await page.route(/\/runs(\?|$)/, route => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ runs: [{ id: "run-1", conversation_id: "conv-synthetic", bot_id: "bot-synthetic", kind: "chat", status: "running", created_at: new Date(Date.now() - 4000).toISOString(), updated_at: new Date().toISOString() }] }) }));
    await page.goto(origin + "/");
    await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
    await page.locator(".composer").waitFor({ timeout: 15000 });
    await page.waitForTimeout(1500);
    await page.screenshot({ path: resolve(out, `${tag}-chat-${mac ? "mac" : "web"}-${width}@2x.png`) });
    await context.close(); continue;
  }
  await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
  await page.locator(".settings-shell .settings-page-body:not([hidden])").waitFor({ timeout: 15000 });
  await page.waitForTimeout(800);
  await page.screenshot({ path: resolve(out, `${tag}-${mac ? "mac" : "web"}-${width}@2x.png`) });
  await context.close();
}
await browser.close(); server.close();
if (errors.length) { console.error(errors.join("\n")); process.exitCode = 1; }
