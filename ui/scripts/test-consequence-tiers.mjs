import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { openUiModules } from "./ui-modules.mjs";

// The three consequence tiers, rendered through the real QuestionCard from the JSON the server sends.
const ui = await openUiModules({ language: "en" });
try {
  const noop = () => {};
  globalThis.window = { matchMedia: () => ({ matches: false, addEventListener: noop, removeEventListener: noop }), addEventListener: noop, removeEventListener: noop, location: { href: "http://localhost/" } };
  globalThis.document = { documentElement: { lang: "en", dataset: {} }, addEventListener: noop, removeEventListener: noop };
  const { QuestionCard } = await ui.load("/src/QuestionCard.tsx");
  const { TimezoneProvider } = await ui.load("/src/UserTimezone.tsx");
  const card = (review, status = "pending", answer) => ({
    type: "question", question_id: "q1", conversation_id: "c", run_id: "r", bot_id: "b", question_type: "approval", question: "Send the update?",
    status, ...(answer === undefined ? {} : { answer, answered_by: "person" }), created_at: "2026-01-01T00:00:00Z", updated_at: "2026-01-01T00:00:00Z",
    approval: { action: "Call send", target: "MCP server mail", impact: "May contact others", remember: { kind: "exact" }, standing: { server: "mail", tool: "send" }, review: { source: "auto-review", status: "human_required", reason: "Not covered by the request.", model: "m", risk_level: "medium", confirmation_required: true, policy_version: "mcp-all-external-v9", ...review } },
  });
  const render = item => renderToStaticMarkup(createElement(TimezoneProvider, null, createElement(QuestionCard, { item, onChanged: async () => {} })));
  const light = { tier: "confirm", consequence: { summary: "Rename one draft file", recipient: "", amount: "", affects: "1 draft", reversible: true, outward: false } };
  const strict = { tier: "approval", consequence: { summary: "Email the report", recipient: "dana@example.test", amount: "", affects: "1 message", reversible: false, outward: true } };

  const inline = render(card(light));
  assert.match(inline, /data-testid="inline-confirm"/);
  assert.ok(inline.includes("Rename one draft file") && inline.includes("Allow") && inline.includes("Not now"));
  assert.ok(!inline.includes("approval-card"), "the light tier has no card chrome");
  assert.ok(!render(card(light, "answered", true)).includes("inline-confirm"), "once answered the row folds into the settled record");

  const full = render(card(strict));
  assert.ok(full.includes("approval-card") && full.includes("dana@example.test") && full.includes("Recipient") && full.includes("Reversible") && full.includes("No, it can&#x27;t be undone"));
  assert.ok(full.includes("Leaves your workspace"), "outward chip");
  assert.ok(!full.includes("approval-always") && !full.includes("approval-remember"), "no standing or remembered allowance on an outward or irreversible call");

  const moneyOnly = render(card({ tier: "approval", consequence: { summary: "Pay", recipient: "Shop", amount: "12 USD", affects: "", reversible: true, outward: false } }));
  assert.ok(moneyOnly.includes("12 USD") && !moneyOnly.includes("approval-always"), "an amount keeps the strict card");

  const legacy = render(card({}));
  assert.ok(legacy.includes("approval-card") && !legacy.includes("inline-confirm") && !legacy.includes("Recipient"), "a card without a consequence renders as before");
  const cautious = render(card({ tier: "approval", consequence: light.consequence }));
  assert.ok(cautious.includes("approval-card") && !cautious.includes("inline-confirm"), "cautious promotes the light call to the full card");
  console.log("PASS consequence tiers");
} finally { await ui.close?.(); }
