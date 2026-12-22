// Synthetic browser preview in a new chat: a running browser tool opens only its
// in-chat session; completion collapses it with elapsed time. No live account.
// Run: PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs node ui/scripts/test-computer-session.mjs
import assert from "node:assert/strict";
import { startUi, installStubs, launch } from "./computer-window-fixture.mjs";

const { server, origin } = await startUi();
const browser = await launch();
const now = new Date(Date.now() - 9_000).toISOString();
const conversation = { id: "conv-synthetic", kind: "dm", name: "Mochi", bot_id: "bot-synthetic", bot_ids: ["bot-synthetic"], updated_at: now };
const runId = "run-browser-session";
const message = { id: "msg-session", conversation_id: conversation.id, seq: 1, role: "user", content: "Check the open page", created_at: now, run_id: runId };
const run = { id: runId, conversation_id: conversation.id, bot_id: "bot-synthetic", status: "running", model: "synthetic", origin_conversation_id: conversation.id, trigger_message_id: message.id, queue_seq: 1, created_at: now, updated_at: now };
const browserActivity = { conversation_id: conversation.id, bot_id: "bot-synthetic", run_id: runId, call_id: "call-browser", name: "computer_browser", arguments: JSON.stringify({ action: "browser.snapshot" }), result: "", status: "completed", truncated: false, started_at: now, updated_at: now };
const state = { conversation, messages: [message], info: { kind: "firecracker", state: "ready" }, ownership: { owner: { kind: "bot", bot_id: run.bot_id, run_id: runId, conversation_id: conversation.id }, waiting: [] }, requests: [] };
let mode = "browser";
let status = "running";
let previewRequests = 0;
let desktopRequests = 0;
let previewOffline = false;
let auto = true;
let previewStoppedAt = 0;
// Make a real-sized synthetic JPEG through Chromium, matching the live preview contract.
const imagePage = await browser.newPage({ viewport: { width: 1280, height: 800 } });
await imagePage.setContent('<main style="box-sizing:border-box;width:1280px;height:800px;background:#cfe8f2;padding:90px;font:48px sans-serif;color:#27465c"><header style="background:#27465c;color:white;padding:20px">Synthetic browser</header><p>Preview fixture · 1280 × 800</p></main>');
const previewImage = `data:image/jpeg;base64,${(await imagePage.screenshot({ type: "jpeg", quality: 80 })).toString("base64")}`;
await imagePage.setContent('<body style="margin:0;background:#264b45;color:white;font:36px sans-serif"><header style="padding:10px 28px;background:#193932">Synthetic desktop</header><main style="margin:70px 130px;background:#f8f7f5;color:#37444b;border-radius:16px;height:500px"><header style="padding:18px 30px;background:#e5e5e5;border-radius:16px 16px 0 0">Files</header><p style="padding:16px 40px">Documents</p><p style="padding:16px 40px">Downloads</p></main></body>');
const desktopImage = `data:image/jpeg;base64,${(await imagePage.screenshot({ type: "jpeg", quality: 80 })).toString("base64")}`;
await imagePage.close();
const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, locale: "en-US" });
const page = await context.newPage();
const errors = [];
page.on("pageerror", error => errors.push(error.message));
await installStubs(page, state);
// Override only the run/tool endpoints; all other workspace APIs use the shared fixture.
await page.route("**/api/**", async route => {
  const url = new URL(route.request().url());
  const path = url.pathname;

  const json = body => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
  if (path === "/api/automation-settings") return json({ items: [{ key: "widget_computer_auto", value: auto }] });
  if (path === "/api/config") return json({ model_configured: true, default_model: "synthetic", provider: "synthetic", computer: { backend: "kvm", available: true, attached: true, host_backend: "kvm", capabilities: { desktop: true, browser: true } } });
  if (path === `/api/conversations/${conversation.id}/messages`) return json({ messages: state.messages, has_more: false, event_cursor: 0 });
  if (path === `/api/conversations/${conversation.id}/runs`) return json({ runs: [{ ...run, status }] });
  if (path === `/api/conversations/${conversation.id}/tools`) {
    const activities = mode === "browser"
      ? [
        { ...browserActivity, name: "computer_browser", arguments: JSON.stringify({ action: "browser.snapshot" }), updated_at: now },
        { ...browserActivity, call_id: "call-navigate", name: "browser_navigate", arguments: JSON.stringify({ url: "https://example.test" }), updated_at: new Date(Date.parse(now) + 1000).toISOString() },
      ]
      : [{ ...browserActivity, name: mode === "mac" ? "computer_browser" : "computer_desktop", updated_at: new Date(Date.parse(now) + 2300).toISOString(), arguments: JSON.stringify(mode === "mac" ? { action: "browser.snapshot", computer_id: "personal-mac" } : { action: "desktop.capture" }) }];
    return json({ activities: activities.reverse(), summaries: [] });
  }
  if (path === `/api/runs/${runId}/desktop-preview`) {
    desktopRequests++;
    return json({ image_url: desktopImage });
  }
  if (path === `/api/runs/${runId}/browser-preview`) {
    previewRequests += 1;
    if (previewOffline) return route.fulfill({ status: 409, json: { error: { code: "preview_unavailable" } } });
    return json({ image_url: previewImage, target_id: "synthetic-target", host: "example.test" });
  }
  return route.fallback();
});

try {
  await page.goto(origin + "/");
  await page.locator(`.conversation-row`).filter({ hasText: "Mochi" }).first().click();
  // The owner Bot can view its own browser preview while its browser tool runs.
  await page.locator('.computer-session[data-mode="browser"][data-state="live"] img').waitFor({ state: "visible", timeout: 15_000 });
  assert.ok(previewRequests > 0, "browser mode fetches the run browser preview");
  assert.deepEqual(await page.locator('.computer-session[data-mode="browser"] img').evaluate(img => [img.naturalWidth, img.naturalHeight]), [1280, 800], "the preview carries a real-sized 1280x800 JPEG");
  assert.equal(await page.locator(".computer-session").count(), 1, "browser_navigate and computer_browser group into one session");
  assert.equal(await page.locator('.widget-column [data-card="computer"]').count(), 0, "browser activity never auto-opens the desktop widget");
  if (process.env.COMPUTER_SESSION_SHOT) await page.screenshot({ path: process.env.COMPUTER_SESSION_SHOT, fullPage: true });

  assert.equal(await page.locator(".computer-session-host").innerText(), "example.test");
  const initialWidth = (await page.locator(".computer-session").boundingBox()).width;
  await page.locator(".computer-session").getByRole("button", { name: "Enlarge" }).click();
  assert.ok((await page.locator(".computer-session").boundingBox()).width > initialWidth);
  await page.locator(".computer-session").getByRole("button", { name: "Shrink" }).click();
  previewOffline = true;
  await page.getByText("Preview unavailable. Retrying…").waitFor({ timeout: 5000 });
  assert.equal(await page.locator(".computer-session img, .computer-session-host, [data-card=computer]").count(), 0, "no stale frame or desktop fallback on loss");
  previewOffline = false;
  await page.locator(".computer-session img").waitFor({ timeout: 7000 });
  // Folding removes the frame and stops its poll; showing it again resumes polling.
  await page.locator('.computer-session[data-mode="browser"] button[aria-expanded]').click();
  await page.locator(".computer-session img").waitFor({ state: "detached" });
  previewStoppedAt = previewRequests;
  await page.waitForTimeout(1300);
  assert.equal(previewRequests, previewStoppedAt, "a folded browser session stops polling");
  await page.locator('.computer-session[data-mode="browser"] button[aria-expanded]').click();
  await page.waitForTimeout(1200);
  assert.ok(previewRequests > previewStoppedAt, "showing the browser session resumes polling");

  await page.setViewportSize({ width: 390, height: 844 });
  const inline = page.locator(".computer-session");
  await inline.getByRole("button", { name: "Enlarge" }).click();
  await page.waitForFunction(() => {
    const frame = document.querySelector(".computer-session-frame");
    return frame && frame.scrollWidth > frame.clientWidth && frame.scrollHeight > frame.clientHeight;
  }, null, { timeout: 6000 });
  assert.ok(await inline.evaluate(node => node.scrollWidth <= node.clientWidth), "magnification pans inside the preview on a phone");
  await inline.getByRole("button", { name: "Shrink" }).click();
  assert.equal(desktopRequests, 0, "a phone browser preview never opens a desktop stream, even on error");
  await page.setViewportSize({ width: 1280, height: 900 });

  // End the same run; the inline session should collapse and retain its duration.
  state.ownership = { owner: null, waiting: [] };
  await page.locator('.computer-session[data-state="ended"]').waitFor({ timeout: 5000 });
  assert.equal(await page.locator(".computer-session img").count(), 0, "losing ownership removes the frame without reloading");
  status = "done";
  await page.reload();
  await page.locator('.computer-session[data-state="ended"]').waitFor({ state: "visible", timeout: 15_000 });
  assert.match(await page.locator('.computer-session[data-state="ended"]').innerText(), /1\.0s/, "ended session shows elapsed time");

  // A desktop capture is not a browser tab preview and must not request one.
  mode = "desktop";
  status = "running";
  const beforeDesktop = previewRequests;
  state.ownership = { owner: { kind: "bot", bot_id: run.bot_id, run_id: runId, conversation_id: conversation.id }, waiting: [] };
  await page.reload();
  await page.locator('.computer-session[data-mode="desktop"]').waitFor({ state: "visible", timeout: 15_000 });
  assert.equal(previewRequests, beforeDesktop, "desktop mode does not request browser preview");
  assert.equal(await page.locator(".computer-session").count(), 1, "desktop mode stays inline without opening the full screen");

  assert.equal(desktopRequests, 0, "a wide window uses the existing interactive desktop without a second preview");
  await page.setViewportSize({ width: 390, height: 844 });
  // Start with the phone layout, where desktop use never opens a full-screen sheet by itself.
  await page.goto(origin + "/b/" + run.bot_id);
  await inline.locator("img").waitFor({ timeout: 15000 });
  assert.ok(desktopRequests > 0, "a phone gets a run-bound desktop preview");
  assert.ok(await inline.locator("img").evaluate((img, src) => img.src === src, desktopImage), "desktop pixels replace the page image");
  assert.equal(previewRequests, beforeDesktop, "a desktop preview never requests a browser frame");
  assert.equal(await page.locator(".computer-detail, .remote-desktop").count(), 0, "the inline phone preview is read-only");
  if (process.env.COMPUTER_SESSION_PHONE_SHOT) await page.screenshot({ path: process.env.COMPUTER_SESSION_PHONE_SHOT });
  state.ownership = { owner: null, waiting: [] };
  await inline.locator("img").waitFor({ state: "detached", timeout: 6000 });
  assert.equal(await inline.getAttribute("data-state"), "ended");
  assert.equal(await inline.locator(".computer-session-duration").innerText(), "2.3s");
  const stopped = desktopRequests;
  await page.waitForTimeout(1200);
  assert.equal(desktopRequests, stopped, "the phone stops polling as soon as the lease ends");
  await page.setViewportSize({ width: 1280, height: 900 });

  // A personal Mac activity is excluded even with a matching Bot owner.
  const beforeUnmatched = previewRequests;
  mode = "mac";
  state.ownership = { owner: { kind: "bot", bot_id: run.bot_id, run_id: runId, conversation_id: conversation.id }, waiting: [] };
  await page.reload();
  await page.waitForTimeout(1200);
  assert.equal(await page.locator(".computer-session").count(), 0, "Mac browser activity is not rendered in the Bot computer session");
  assert.equal(previewRequests, beforeUnmatched, "Mac browser activity never fetches the run preview");

  // A browser tool with ownership elsewhere is historical and never fetches a frame.
  mode = "browser";
  state.ownership = { owner: { kind: "bot", bot_id: run.bot_id, run_id: runId, conversation_id: "other-conversation" }, waiting: [] };
  await page.reload();
  await page.locator('.computer-session[data-mode="browser"][data-state="ended"]').waitFor({ state: "visible", timeout: 15_000 });
  await page.waitForTimeout(1200);
  assert.equal(previewRequests, beforeUnmatched, "an owner in another conversation never fetches the run preview");
  // The automatic preference must be read before fetching any picture.
  auto = false;
  state.ownership.owner.conversation_id = conversation.id;
  await page.reload();
  await page.locator('.computer-session[data-state="live"]').waitFor({ timeout: 8000 });
  assert.equal(previewRequests, beforeUnmatched);
  await page.locator(".computer-session").getByRole("button", { name: "Preview" }).click();
  await page.locator(".computer-session img").waitFor({ timeout: 5000 });
  assert.deepEqual(errors, []);
  console.log("ok - inline browser session, ended duration, and desktop exclusion");
} finally {
  await browser.close();
  await server.close();
}
