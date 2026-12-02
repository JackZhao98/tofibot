// Synthetic render of the three consequence tiers and the auto-allow setting; no API.
import "../../src/cascade.css";
import { createRoot } from "react-dom/client";
import { QuestionCard } from "../../src/QuestionCard";
import { TimezoneProvider } from "../../src/UserTimezone";
import { i18nReady } from "../../src/i18n";
import { SettingsCard, SettingsRow, Segmented } from "../../src/settings/components";
import "../../src/skin/fonts.css";
import "../../src/styles.css";
import "../../src/skin/default.css";
import "../../src/desktop-system.css";
import "../../src/conversation-workspace.css";

const at = "2026-10-03T09:00:00Z";
const card = (id: string, question: string, review: Record<string, unknown>) => ({
  type: "question", question_id: id, conversation_id: "c", run_id: "r", bot_id: "b", question_type: "approval", question, status: "pending", created_at: at, updated_at: at,
  approval: { action: "Call tool", target: "MCP server notes", impact: "The external server may change data or contact others.", review: { source: "auto-review", status: "human_required", reason: "Not covered by the request.", model: "m", risk_level: "medium", confirmation_required: true, policy_version: "mcp-all-external-v9", ...review } },
}) as never;
const items = [
  card("light", "Rename the draft?", { tier: "confirm", consequence: { summary: "Rename one draft page to match the new title.", recipient: "", amount: "", affects: "1 page", reversible: true, outward: false } }),
  card("strict", "Send the weekly report?", { risk_level: "high", tier: "approval", consequence: { summary: "Email the weekly report.", recipient: "dana@example.test", amount: "", affects: "1 message", reversible: false, outward: true } }),
];
const noop = async () => {};
function Page() {
  return <TimezoneProvider><div className="workspace"><main style={{ maxWidth: 720, margin: "24px auto", padding: "0 16px", display: "grid", gap: 20 }}>
    <section id="tier-light">{<QuestionCard item={items[0]} onChanged={noop} />}</section>
    <section id="tier-strict"><QuestionCard item={items[1]} onChanged={noop} /></section>
    <section id="setting"><SettingsCard><SettingsRow label="How much to auto-allow" description="Low-effect, reversible calls ask in one line. Outward-facing, irreversible or paid calls ask on a full card." control={<Segmented label="How much to auto-allow" value="balanced" options={[{ value: "cautious", label: "Cautious" }, { value: "balanced", label: "Balanced" }, { value: "hands_off", label: "Hands-off" }]} onChange={() => {}} />} /></SettingsCard></section>
  </main></div></TimezoneProvider>;
}
void i18nReady.then(() => createRoot(document.getElementById("root")!).render(<Page />));
