// Screenshots of steering a working Bot: queued messages (Edit / Cancel / Send now), a Send now pending, and the state after Stop all
// (partial reply kept, STOPPED, a dropped message with Restore). Synthetic data only, 2x, light and dark, desktop and phone.
// Run: PLAYWRIGHT_MODULE=<playwright/index.mjs> SHOT_DIR=/abs/dir node scripts/shot-steer.mjs
import { mkdirSync } from "node:fs";
import { resolve } from "node:path";
import { installStubs, launch, startUi, ui } from "./computer-window-fixture.mjs";
import { BOT, BOT2, DM, GROUP, DM2, NOW } from "./widgets-fixture.mjs";

const out = process.env.SHOT_DIR || resolve(ui, "../artifacts/steer");
mkdirSync(out, { recursive: true });
const m = (n, role, content, extra = {}) => ({ id: `msg-${n}`, conversation_id: DM.id, seq: n, role, content, created_at: `2026-10-26T11:0${n}:00Z`, sender_bot_id: role === "assistant" ? BOT.id : undefined, ...extra });
const run = (id, status) => ({ id, conversation_id: DM.id, bot_id: BOT.id, status, model: "default", created_at: "2026-10-26T11:01:00Z", updated_at: NOW, queue_seq: 1 });
const scenes = {
  queued: { runs: [run("run-1", "running")], messages: [m(1, "user", "Summarize the Q3 report and list the open risks."), m(2, "user", "Also check the projector booking for Friday.", { delivery: "queued" }), m(3, "user", "And mail me the result when it is done.", { delivery: "queued" })] },
  sending: { runs: [run("run-1", "running")], messages: [m(1, "user", "Summarize the Q3 report and list the open risks."), m(2, "user", "Also check the projector booking for Friday.", { delivery: "sending_now" })] },
  stopped: { runs: [run("run-1", "cancelled")], messages: [m(1, "user", "Summarize the Q3 report and list the open risks."), m(2, "assistant", "Revenue grew 12% over Q2. The open risks so far: supplier concentration, and the delayed", { run_id: "run-1" }), m(3, "user", "Also check the projector booking for Friday.", { delivery: "dropped" })] },
};
const { server, origin } = await startUi();
const browser = await launch();
const errors = [];
for (const theme of ["light", "dark"]) for (const [width, height, tag] of [[1100, 760, "desktop"], [390, 800, "phone"]]) for (const [name, scene] of Object.entries(scenes)) {
  const context = await browser.newContext({ viewport: { width, height }, colorScheme: theme, deviceScaleFactor: 2 });
  const page = await context.newPage();
  page.on("pageerror", error => errors.push(`${name} ${theme} ${tag}: ${error.message}`));
  await installStubs(page, { info: { kind: "firecracker", state: "ready" }, capture: "image", messages: scene.messages, conversation: DM });
  await page.route("**/api/**", async route => {
    const p = new URL(route.request().url()).pathname;
    const json = body => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
    if (p === "/api/bots") return json({ bots: [BOT, BOT2] });
    if (p === "/api/conversations") return json({ conversations: [DM, GROUP, DM2] });
    if (p === `/api/conversations/${DM.id}/messages` && route.request().method() === "GET") return json({ messages: scene.messages, has_more: false });
    if (p === `/api/conversations/${DM.id}/runs`) return json({ runs: scene.runs, has_more: false });
    return route.fallback();
  });
  await page.goto(origin + "/");
  await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
  if (width < 700) await page.locator(".conversation-row").first().click();
  await page.locator(".chat-header").waitFor();
  await page.waitForTimeout(1200);
  await page.screenshot({ path: `${out}/${name}-${tag}-${theme}.png` });
  await context.close();
}
await browser.close(); server.close?.();
if (errors.length) { console.log(errors.join("\n")); process.exit(1); }
console.log("shots in", out);
