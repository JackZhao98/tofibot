// Bot-authored UI surfaces: every catalog component renders from validated JSON with client components, input stays local
// until a choice is submitted, and the submit posts one message. Synthetic data; /api is answered in the browser.
// Run: PLAYWRIGHT_MODULE=/path/to/playwright/index.mjs [GENUI_SHOTS=dir] npm run test:genui
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { createFixture } from "./lib/chat-fixture.mjs";

const fixture = await createFixture();
const iso = fixture.iso;
const surfaces = {
  table: { title: "Weekly totals", components: [{ type: "table", columns: [{ label: "Account" }, { label: "Entries", align: "end" }, { label: "Total" }], rows: Array.from({ length: 12 }, (_, i) => [`Account ${i + 1}`, 10 + i * 3, `${(i + 1) * 120}.50`]) }] },
  key_value: { title: "Run summary", components: [{ type: "key_value", items: [{ label: "Started", value: "2026-10-13 10:00 UTC" }, { label: "Duration", value: "4 min 12 s" }, { label: "Files changed", value: "7" }, { label: "Status", value: "Completed without errors" }] }] },
  choice: { title: "Pick a rollout", components: [{ type: "choice", id: "rollout", mode: "single", prompt: "Which rollout should I prepare?", options: [{ id: "all", label: "Everyone at once", description: "Fastest, no rollback window" }, { id: "stage", label: "Staged over a week" }, { id: "pilot", label: "Pilot group first", description: "Two teams, then everyone" }], submit_label: "Choose rollout" }] },
  multi: { components: [{ type: "choice", id: "files", mode: "multi", prompt: "Which reports should I include?", options: [{ id: "a", label: "Ledger" }, { id: "b", label: "Totals" }, { id: "c", label: "Exceptions" }] }] },
  chart: { title: "Entries per week", components: [{ type: "chart", kind: "line", x_label: "Week", series: [{ name: "Entries", points: [["W1", 12], ["W2", 18], ["W3", 15], ["W4", 27], ["W5", 31], ["W6", 29]].map(([x, y]) => ({ x, y })) }] }, { type: "chart", kind: "bar", title: "Totals by account", series: [{ name: "2025", points: [["A", 40], ["B", 25], ["C", 60]].map(([x, y]) => ({ x, y })) }, { name: "2026", points: [["A", 55], ["B", 20], ["C", 72]].map(([x, y]) => ({ x, y })) }] }] },
  checklist: { title: "Migration steps", components: [{ type: "checklist", items: [{ label: "Back up the ledger", state: "done" }, { label: "Apply schema change", state: "done" }, { label: "Rebuild indexes", state: "active", note: "About 3 minutes left" }, { label: "Verify totals", state: "pending" }] }] },
  comparison: { title: "Plans", components: [{ type: "comparison", options: [{ name: "Basic" }, { name: "Team", recommended: true }, { name: "Scale" }], rows: [{ label: "Seats", values: [3, 25, "Unlimited"] }, { label: "History", values: ["30 days", "1 year", "Forever"] }, { label: "Support", values: ["Email", "Email and chat", "Dedicated"] }] }] },
};
const cards = Object.entries(surfaces).map(([name, spec], i) => ({
  id: `g_${name}`, conversation_id: "dm_a", seq: 100 + i, role: "assistant", kind: "ui_card", sender_bot_id: "bot_a", run_id: "run_m39", content: `Card\n${name}`, created_at: iso(1000 + i),
  card: { type: "ui", body: `Card ${name}`, spec },
}));
const messages = [...fixture.history().slice(-3), ...cards];
const posted = [];
const route = async (route, list) => {
  const request = route.request();
  if (request.method() === "POST" && new URL(request.url()).pathname === "/api/conversations/dm_a/messages") {
    posted.push(request.postDataJSON());
    await route.fulfill({ status: 200, json: { message: { id: "u1", conversation_id: "dm_a", seq: 200, role: "user", content: posted.at(-1).content, created_at: iso(2000), client_message_id: posted.at(-1).client_message_id } } });
    return true;
  }
  return false;
};
let failed = 0;
const check = async (name, run) => { try { await run(); console.log(`ok - ${name}`); } catch (error) { failed++; console.log(`not ok - ${name}\n    ${String(error.message).split("\n")[0]}`); } };
const shots = process.env.GENUI_SHOTS;
if (shots) mkdirSync(shots, { recursive: true });
for (const theme of ["light", "dark"]) {
  const { page, errors } = await fixture.open({ route, messages, theme, contextOptions: { deviceScaleFactor: 2 }, viewport: { width: 900, height: 900 }, waitFor: ".tb-gen" });
  try {
    if (shots) {
      await page.addStyleTag({ content: "form.composer, .tb-jump, .tb-jump-btn, [class*=jump]{display:none!important}" });
      await page.getByText("Staged over a week").click();
      await page.getByText("Ledger", { exact: true }).click();
      for (const name of Object.keys(surfaces)) {
        const card = page.locator(".message-ui-card .tb-gen").nth(Object.keys(surfaces).indexOf(name));
        await card.scrollIntoViewIfNeeded();
        await card.screenshot({ path: `${shots}/${name}-${theme}.png` });
      }
      await page.reload(); await page.locator(".tb-gen").first().waitFor();
    }
    await check(`${theme}: every component renders`, async () => {
      assert.equal(await page.locator(".tb-gen").count(), Object.keys(surfaces).length);
      assert.equal(await page.locator(".tb-gen .tb-table").count(), 1);
      assert.equal(await page.locator(".tb-gen-chart svg").count(), 2);
      assert.equal(await page.locator(".tb-gen-steps li").count(), 4);
      assert.equal(await page.locator(".tb-gen-cmp tbody tr").count(), 3);
      assert.equal(await page.locator(".tb-gen-kv > div").count(), 4);
    });
    await check(`${theme}: long tables fold to ten rows`, async () => {
      assert.equal(await page.locator(".tb-gen-table tbody tr").count(), 10);
      await page.getByRole("button", { name: /Show all 12/ }).click();
      assert.equal(await page.locator(".tb-gen-table tbody tr").count(), 12);
      await page.getByRole("button", { name: "Show fewer" }).click();
    });
    await check(`${theme}: chart lines are smooth, exact and unscaled`, async () => {
      const box = await page.locator(".tb-gen-chart svg").first().evaluate(svg => ({ w: svg.getAttribute("width"), h: svg.getAttribute("height"), vb: svg.getAttribute("viewBox"), curve: /C/.test(svg.querySelector("path[stroke]")?.getAttribute("d") ?? "") }));
      assert.equal(box.vb, `0 0 ${box.w} ${box.h}`);
      assert.ok(box.curve);
    });
    if (theme === "light") await check("a choice stays local until submit, then posts one message", async () => {
      const submit = page.getByRole("button", { name: "Choose rollout" });
      assert.equal(await submit.isDisabled(), true);
      await page.getByText("Staged over a week").click();
      assert.equal(posted.length, 0);
      await page.getByText("Ledger", { exact: true }).click();
      await page.getByText("Totals", { exact: true }).last().click();
      assert.equal(posted.length, 0);
      await submit.click();
      await page.getByText("Sent", { exact: true }).first().waitFor();
      assert.equal(posted.length, 1);
      assert.equal(posted[0].content, "Which rollout should I prepare?: Staged over a week [choice rollout: stage]");
      assert.equal(await submit.count(), 0);
      posted.length = 0;
    });
    await check(`${theme}: no page errors`, async () => assert.deepEqual(errors, []));
  } finally { await page.close(); }
}
await fixture.close();
process.exit(failed ? 1 : 0);
