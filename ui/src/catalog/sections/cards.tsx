// Cards in the timeline: the question card in all its forms, the approval card it draws with, handover cards and
// the "Always allow" surfaces. QuestionCard takes the same JSON the server sends, so these are its real states.
import { QuestionCard } from "../../QuestionCard";
import { TakeoverBanner } from "../../HandoverCards";
import { ApprovalCard } from "../../ApprovalCard";
import { StandingAllowances } from "../../StandingAllowances";
import { PermissionsPage } from "../../settings/SettingsPages";
import { MemberTask, TaskCard } from "../../TaskCard";
import { PlanDock, PlanHistoryRow } from "../../PlanCard";
import type { Run, RunPlan, WorkItem } from "../../types";
import type { TaskCardModel } from "../../taskCards";
import { BotAvatar } from "../../BotAvatar";
import { REMEMBERED_APPROVAL_ACTOR, STANDING_ALLOWANCE_ACTOR, type Question } from "../../questionTimeline";
import { json } from "../sandbox";
import { at, bot, isolated, pendingApproval } from "../world";
import type { CatalogSection, CatalogState } from "../types";

const changed = async () => {};
const noop = () => {};
const base = { conversation_id: "dm_mochi", bot_id: "bot_mochi", run_id: "run_q", type: "question" as const, status: "pending" as const, created_at: at(41), updated_at: at(41) };
const q = (id: string, extra: Partial<Question>): Question => ({ ...base, question_id: `q_${id}`, question_type: "yes_no", question: "Should I book the small room for Thursday at 15:00?", ...extra });
const card = (id: string, label: string, item: Question, extra: Partial<CatalogState> & { group?: boolean; archived?: boolean } = {}): CatalogState => {
  const { group, archived, ...state } = extra;
  return { id, label, kind: "inline", render: () => <QuestionCard item={item} bot={bot(item.bot_id)} group={group} archived={archived} onChanged={changed} />, ...state };
};
const answered = (answer: Question["answer"], by = "user"): Partial<Question> => ({ status: "answered", answer, answered_by: by, updated_at: at(42) });
const SKILL_FACTS = { kind: "skill_install" as const, name: "invoice-helper", change_id: "#a1b2c3d4e5f6", skill: { description: "Summarize invoices", excerpt: "Fetch invoices and summarize them.", allowed_tools: ["Bash", "Read"], files: ["SKILL.md (120 B)", "fetch.sh (40 B)"], has_scripts: true } };

const PUBLISH_FACTS = { kind: "skill_publish_version" as const, name: "invoice-helper", change_id: "#0f1e2d3c4b5a", skill: { description: "Summarize invoices", files: ["SKILL.md (140 B)", "fetch.py (60 B)"], has_scripts: true, new_version: 3, added: ["fetch.py"], removed: ["fetch.sh"], changed: ["SKILL.md"], enabled_bots: 2 } };

/** Answers fail, so a click shows the card's error state. */
const refusing = isolated();
const failingServer: typeof refusing = (url, init) => url.pathname.endsWith("/answer") ? json({ error: { code: "unavailable", message: "Synthetic: the server is busy" } }, 503) : refusing(url, init);

export const questions: CatalogSection = {
  id: "questions", number: "13", title: "Question card (QuestionCard)", context: ["catalog-column"], server: failingServer,
  states: [
    card("yes-no", "Yes / no, waiting", q("yes_no", {})),
    card("single", "Single choice", q("single", { question_type: "single_choice", question: "Which room should I book?", options: [{ id: "small", label: "Small room" }, { id: "big", label: "Big room" }, { id: "online", label: "Online only" }] })),
    card("multi", "Multiple choice with \"Other\"", q("multi", { question_type: "multi_choice", question: "Who should get the summary?", allow_other: true, min_selections: 1, options: [{ id: "launch", label: "Launch list" }, { id: "board", label: "Board" }, { id: "press", label: "Press" }] })),
    card("text", "Free text", q("text", { question_type: "text", question: "What should the subject line say?" })),
    card("form", "Web form (with a password field)", q("form", { question_type: "form", question: "Sign in to the synthetic portal", source_url: "https://portal.example.test", fields: [{ id: "email", label: "Email", type: "email", required: true, placeholder: "you@example.test" }, { id: "password", label: "Password", type: "password", required: true }] })),
    card("approval", "Approval", pendingApproval()),
    card("approval-facts", "Approval with server-checked facts", pendingApproval("dm_mochi", { question_id: "q_facts", question: "Install a Skill?", approval: { action: "Install invoice-helper", target: "extension skill_install invoice-helper #a1b2c3d4e5f6", impact: "The Bot can run its scripts", facts: SKILL_FACTS } })),
    card("approval-publish", "Approval to publish a Skill version", pendingApproval("dm_mochi", { question_id: "q_publish", question: "Publish a new version of invoice-helper?", approval: { action: "Publish invoice-helper v3", target: "extension skill_publish_version invoice-helper #0f1e2d3c4b5a", impact: "Every Bot that has the Skill on follows it", facts: PUBLISH_FACTS } })),
    card("approval-setting", "Approval to change a setting (approval mode, looser limit)", pendingApproval("dm_mochi", { question_id: "q_setting", question: "Let me decide the routine tool calls for you?", approval: { action: "Switch approval mode to Auto", target: "setting permissions.approval_mode #0123456789ab", impact: "You will be asked less often", facts: { kind: "setting_change", name: "permissions.approval_mode", change_id: "#0123456789ab", setting: { key: "permissions.approval_mode", label_key: "settings:approval.label", scope: "account", old: "ask", new: "auto", effect_code: "approval_mode_auto", effect: "The reviewer decides most tool calls without asking you, so Bots act with fewer questions.", link: "/settings/permissions#mode", loosens: true } } } })),
    card("approval-setting-bot", "Approval to change another Bot's setting", pendingApproval("dm_mochi", { question_id: "q_setting_bot", question: "Rename Taro to Taro Two?", approval: { action: "Rename a Bot", target: "setting bot.name bot_taro #a1b2c3d4e5f6", impact: "The name changes in every chat", facts: { kind: "setting_change", name: "bot.name", change_id: "#a1b2c3d4e5f6", setting: { key: "bot.name", label_key: "chat:botPanel.name", scope: "bot", target_name: "Taro", old: "Taro", new: "Taro Two", effect_code: "bot_identity", effect: "Another Bot's name or instructions change.", link: "/b/bot_taro/settings#identity" } } } })),
    card("approval-standing", "Approval offering \"Always allow\"", pendingApproval("dm_mochi", { question_id: "q_standing", question: "Create the calendar event?", approval: { action: "Create a calendar event", target: "calendar.create_event", impact: "Adds one event", standing: { server: "calendar", tool: "create_event" } } })),
    card("reviewing", "Approval under automatic review", pendingApproval("dm_mochi", { question_id: "q_review", approval: { ...pendingApproval().approval!, review: { source: "auto-review", status: "reviewing", reason: "", model: "synthetic-model" } } })),
    card("error", "Answer failed", q("error", {}), { note: "the server refused the answer", drive: async step => { await step.click(".approval-accept"); await step.find(".approval-error"); } }),
    card("answered", "Answered by you", q("answered", answered(true))),
    card("answered-choice", "Answered, choice", q("answered_choice", { question_type: "single_choice", question: "Which room should I book?", options: [{ id: "small", label: "Small room" }, { id: "big", label: "Big room" }], ...answered("small") })),
    card("answered-auto", "Approved by automatic review", pendingApproval("dm_mochi", { question_id: "q_auto", ...answered(true, "auto-review"), approval: { ...pendingApproval().approval!, review: { source: "auto-review", status: "approved", reason: "Sending a summary to a known list is routine.", model: "synthetic-model", risk_level: "low" } } })),
    card("answered-remembered", "Approved by a remembered approval", pendingApproval("dm_mochi", { question_id: "q_remembered", ...answered(true, REMEMBERED_APPROVAL_ACTOR) })),
    card("answered-standing", "Approved by \"Always allow\"", pendingApproval("dm_mochi", { question_id: "q_standing_done", ...answered(true, STANDING_ALLOWANCE_ACTOR), approval: { action: "Create a calendar event", target: "calendar.create_event", impact: "Adds one event", standing: { server: "calendar", tool: "create_event" } } })),
    card("declined", "Declined", pendingApproval("dm_mochi", { question_id: "q_declined", ...answered(false) })),
    card("expired", "Expired", q("expired", { status: "expired" })),
    card("cancelled", "Cancelled", q("cancelled", { status: "cancelled" })),
    card("superseded", "Superseded by your message", q("superseded", { status: "cancelled", superseded: true, answered_by: "superseded" })),
    card("superseded-approval", "Approval, superseded by your message", pendingApproval("dm_mochi", { question_id: "q_superseded", status: "cancelled", superseded: true, answered_by: "superseded", updated_at: at(42) })),
    card("run-done", "Run already finished", q("run_done", { status: "run_done" })),
    card("archived", "In an archived chat", q("archived", {}), { archived: true }),
    card("group", "In a group", q("group", { bot_id: "bot_nori", conversation_id: "grp_launch" }), { group: true }),
  ],
};

const facts = [{ label: "Action", value: "Send an email to launch@example.test" }, { label: "Impact", value: "Twelve people receive the summary" }];
const approval = (id: string, label: string, props: Partial<Parameters<typeof ApprovalCard>[0]>, extra: Partial<CatalogState> = {}): CatalogState =>
  ({ id, label, kind: "inline", render: () => <ApprovalCard title="Send the weekly summary to the launch list?" avatar={<BotAvatar id="bot_mochi" mini />} time="12:41" facts={facts} payload={'{\n  "to": "launch@example.test"\n}'} onAnswer={noop} {...props} />, ...extra });

export const approvals: CatalogSection = {
  id: "approvals", number: "14", title: "Approval card (ApprovalCard)", context: ["catalog-column"],
  states: [
    approval("pending", "Waiting", {}),
    approval("verified", "With server-checked facts", { verified: [{ label: "Server", value: "calendar" }, { label: "Tool", value: "create_event" }], verifiedTitle: "Checked by Tofi", factsCaption: "Written by the Bot" }),
    approval("remember", "With \"Approve and remember\"", { onRemember: noop, rememberHint: "Later calls to the same address in this chat go ahead without asking." }),
    approval("always", "With \"Always allow\"", { onAlwaysAllow: noop, alwaysAllowHint: "Mochi may use calendar.create_event without asking, also when nobody is watching." }),
    approval("standing-manage", "With \"Always allow\" and the Manage link to the tool's row in Connections", { onAlwaysAllow: noop, alwaysAllowHint: "Always allow lets Mochi use create_event on calendar without asking, also when it works on its own, until you revoke it in Settings.", manage: { label: "Manage create_event on calendar in Settings", onClick: noop } }),
    approval("standing-decided", "Decided by a standing allowance, with Manage to Permissions", { resolution: { label: "Approved by a standing allowance", accepted: true }, manage: { label: "Manage allowances in Settings", onClick: noop } }),
    approval("busy", "Working", { busy: "accept" }),
    approval("error", "Failed", { error: "Synthetic: the answer was not saved" }),
    approval("payload-open", "Arguments open", {}, { drive: async step => { await step.click(".approval-payload summary"); } }),
    approval("hover-accept", "Approve button, hover", {}, { force: [{ selector: ".approval-accept", state: "hover" }] }),
    approval("focus-accept", "Approve button, keyboard focus", {}, { force: [{ selector: ".approval-accept", state: "focus" }] }),
    approval("disabled", "Disabled", { disabled: true, note: "This chat is archived." }),
    approval("approved", "Approved", { resolution: { label: "Approved", accepted: true } }),
    approval("declined", "Declined", { resolution: { label: "Declined", accepted: false } }),
  ],
};

const handoverBase = { ...base, conversation_id: "dm_mochi" };
const takeover = (extra: Partial<Question> = {}): Question => ({ ...handoverBase, question_id: "q_take", question_type: "takeover", question: "Enter the verification code for the synthetic account.", source_url: "https://login.example.test", ...extra });
const connection = (extra: Partial<Question> = {}): Question => ({ ...handoverBase, question_id: "q_conn", question_type: "connection", question: "Connect Notes so I can file the summary.", target: "notes", ...extra });

const CHECKLIST: TaskCardModel["items"] = [
  { id: "c1", text: "Collect the venue quotes", status: "done" }, { id: "c2", text: "Compare price and distance", status: "done" }, { id: "c3", text: "Check the room is free on Thursday", status: "done" },
  { id: "c4", text: "Draft the booking mail", status: "open" }, { id: "c5", text: "Ask the board for a budget exception", status: "blocked", reason: "Waiting for the board" },
];
/** A time m minutes from now: the card counts the minutes left against the real clock. */
const soon = (m: number) => new Date(Date.now() + m * 60_000 + 30_000).toISOString();
const PLAN: TaskCardModel["items"] = [
  { id: "p1", text: "Hotels · Nori", status: "done", task_id: "part_hotels", bot_id: "bot_nori", bot_name: "Nori", task_status: "done" },
  { id: "p2", text: "Itinerary · Mochi", status: "open", task_id: "part_days", bot_id: "bot_mochi", bot_name: "Mochi", task_status: "in_progress", deadline_at: soon(20), progress_line: "Comparing two routes" },
  { id: "p3", text: "Budget · Nori", status: "blocked", reason: "timed out", task_id: "part_budget", bot_id: "bot_nori", bot_name: "Nori", task_status: "in_progress" },
];
const taskModel = (extra: Partial<TaskCardModel>): TaskCardModel => ({ id: "t_a", title: "Book the venue for the launch", holderId: "bot_miso", holderName: "Miso", status: "in_progress", done: 3, total: CHECKLIST.length, items: CHECKLIST, claimed: true, open: true, paused: false, autoResume: false, ...extra });
const task = (id: string, label: string, model: TaskCardModel, note?: string, drive?: CatalogState["drive"]): CatalogState => ({ id, label, note, kind: "inline", render: () => <TaskCard card={model} />, drive });

// The pinned step list (PlanCard.tsx): the Bot's own list (update_plan), or the checklist of the task its run holds.
const planOf = (run_id: string, bot_id: string, list: [string, RunPlan["steps"][number]["status"]][], extra: Partial<RunPlan> = {}): RunPlan => ({ run_id, conversation_id: "c", bot_id, version: 1, open: true, updated_at: at(-1), steps: list.map(([text, status], index) => ({ id: `s${index}`, text, status })), ...extra });
const planRun = (id: string, bot_id: string, status: Run["status"], plan?: RunPlan): Run => ({ id, conversation_id: "c", bot_id, status, created_at: at(-5), updated_at: at(-1), plan });
const LAUNCH: [string, RunPlan["steps"][number]["status"]][] = [["Read the three expense reports", "done"], ["Check each total against the bank export", "done"], ["Mark the entries that do not match", "in_progress"], ["Draft the summary for the team", "pending"], ["Send the summary", "pending"]];
const PLAN_BOTS = new Map([["bot_miso", { name: "Miso" }], ["bot_mochi", { name: "Mochi" }], ["bot_nori", { name: "Nori" }], ["bot_sesame", { name: "Sesame" }]]);
const PLAN_TASKS: WorkItem[] = [{ id: "t_macros", kind: "task", title: "Support macros", conversation_id: "c", bot_id: "bot_nori", status: "in_progress", assignee_run_id: "run_nori", created_at: at(-5), updated_at: at(-1), checklist: [{ id: "c1", text: "List the five common questions", status: "done" }, { id: "c2", text: "Write one macro per question", status: "open" }] } as WorkItem];
const dock = (id: string, label: string, runs: Run[], note?: string, group = false, drive?: CatalogState["drive"]): CatalogState => ({ id, label, note, kind: "inline", render: () => <PlanDock runs={runs} tasks={PLAN_TASKS} botById={PLAN_BOTS} group={group} openTasks={group ? 2 : 0} onOpenTasks={() => {}} />, drive });

export const handover: CatalogSection = {
  id: "handover", number: "15", title: "Takeover and connection cards (HandoverCards)", context: ["catalog-column"],
  server: isolated({ "/api/extensions/oauth-options": { vm_available: true, web_callback_origin: "", desktop_redirect_uri: "" }, "/api/extensions/mcp": { servers: [{ name: "notes", oauth: { connected: false } }] } }),
  states: [
    card("takeover", "Takeover, waiting", takeover()),
    { id: "takeover-banner", label: "Takeover banner (pinned under the chat header)", note: "the strong call-out while a takeover is open", kind: "inline", render: () => <TakeoverBanner item={takeover({ question: "This site shows a human check before the page loads. Complete it, then hand back.", source_url: "https://onepiece.fandom.com" })} botName="Mochi" onChanged={async () => {}} /> },
    card("takeover-done", "Takeover, done", takeover(answered("done"))),
    card("takeover-cannot", "Takeover, could not do it", takeover(answered("cannot"))),
    card("takeover-expired", "Takeover, expired", takeover({ status: "expired" })),
    card("takeover-group", "Takeover in a group", takeover({ bot_id: "bot_nori" }), { group: true }),
    card("connection", "Connection, waiting", connection()),
    card("connection-connected", "Connection, connected", connection(answered("connected"))),
    card("connection-declined", "Connection, declined", connection(answered("declined"))),
    card("connection-failed", "Connection, failed", connection(answered("failed"))),
    card("connection-archived", "Connection in an archived chat", connection(), { archived: true }),
    // Task cards (decision 0060): one per task, one line, the checklist on request. Task events update them in place.
    task("task-card", "Task card, collapsed", taskModel({}), "holder, checklist progress and the status on one line"),
    task("task-card-open", "Task card, checklist open", taskModel({}), "the title and each item with its state", async step => { await step.click(".task-card .disclosure-toggle"); }),
    task("task-card-todo", "Task card, waiting to start", taskModel({ status: "todo", done: 0, total: 0, items: [], claimed: false })),
    task("task-card-paused", "Task card, paused (the Bot resumes it)", taskModel({ status: "todo", done: 0, total: 0, items: [], claimed: false, paused: true, autoResume: true }), "Resume and Drop under the title; the note says it resumes after the current reply"),
    task("task-card-paused-manual", "Task card, paused (waits for the person)", taskModel({ status: "todo", done: 0, total: 0, items: [], claimed: false, paused: true, autoResume: false }), "the automatic resumes are used up"),
    task("task-card-blocked", "Task card, blocked", taskModel({ status: "blocked", done: 2 })),
    task("task-card-done", "Task card, done", taskModel({ status: "done", done: 3, open: false, items: CHECKLIST.map(item => ({ ...item, status: "done" as const })) })),
    // The card of a lead is its plan: each part is an item with its state, deadline and one line; the holders' words fold under the item.
    task("task-card-plan", "Task card, a plan of parts", taskModel({ title: "Plan three days in Kyoto", holderName: "Miso", done: 1, total: 3, items: PLAN, waiting: [{ name: "Nori", deadlineAt: soon(25) }], progressLine: "Waiting for the other two parts" }), "the parts are items; the line names who it waits on and for how long", async step => { await step.click(".task-card .disclosure-toggle"); }),
    task("task-card-plan-results", "Task card, part results folded", taskModel({ title: "Plan three days in Kyoto", done: 1, total: 3, items: PLAN, results: [{ id: "r1", taskId: "part_hotels", sender: "Nori", text: "Three hotels near Kyoto Station, all under the budget:\n1. Hotel A\n2. Hotel B\n3. Hotel C", at: at(-5) }] }), "the holder's words sit under its item as one collapsed line", async step => { await step.click(".task-card .disclosure-toggle"); }),
    { id: "member-tasks", label: "Member list, tasks a member holds", note: "claimed first, then assigned; no chat line", kind: "inline", render: () => <ul className="member-tasks" style={{ listStyle: "none", padding: 0 }}>
      <MemberTask card={taskModel({ claimed: true })} /><MemberTask card={taskModel({ id: "t_b", title: "Draft the Thursday agenda", claimed: false, status: "todo", done: 0, total: 0, items: [] })} />
    </ul> },
    dock("plan-card", "Step list, one Bot working", [planRun("r1", "bot_miso", "running", planOf("r1", "bot_miso", LAUNCH))], "pinned above the message box; one live mark, on the step in progress"),
    dock("plan-card-folded", "Step list, folded", [planRun("r1", "bot_miso", "running", planOf("r1", "bot_miso", LAUNCH))], "the header carries the step in progress", false, async step => { await step.click(".plan-card-trigger"); }),
    dock("plan-card-waiting", "Step list, waiting for the person", [planRun("r1", "bot_miso", "waiting", planOf("r1", "bot_miso", LAUNCH))], "no live mark while the run waits"),
    dock("plan-card-group", "Step lists in a group", [planRun("run_miso", "bot_miso", "running", planOf("run_miso", "bot_miso", [["Split the launch into parts", "done"], ["Review the pricing page", "in_progress"], ["Join the results", "pending"]])), planRun("run_mochi", "bot_mochi", "running", planOf("run_mochi", "bot_mochi", [["Write the release notes", "in_progress"], ["Check the links", "pending"]])), planRun("run_nori", "bot_nori", "running"), planRun("run_sesame", "bot_sesame", "running", planOf("run_sesame", "bot_sesame", [["Draft the partner email", "in_progress"]]))], "one line per Bot, one open at a time; a checklist holder's card; the fourth Bot folds into +1; the open to-dos line opens the Work panel (it replaced the team board)", true),
    { id: "plan-history", label: "Step list, history of a run that stopped", note: "one quiet line where the card was; opens into the list", kind: "inline", render: () => <PlanHistoryRow attempts={[planRun("r2", "bot_miso", "failed", planOf("r2", "bot_miso", [["Open the ledger", "done"], ["Fix the totals", "in_progress"], ["Report back", "pending"]]))]} />, drive: async step => { await step.click(".plan-history-trigger"); } },
  ],
  gaps: ["Connecting (a popup is open) and popup blocked: need a real OAuth popup.", "Step list, done: the card holds its done state for a moment as its run ends, which needs a live run (test:plan-card-browser)."],
};

const LISTING = {
  allowances: [
    { id: "sa1", bot_id: "bot_mochi", bot_name: "Mochi", server: "calendar", tool: "create_event", state: "active", created_at: at(-3000), use_count: 12, last_used_at: at(-10) },
    { id: "sa2", bot_id: "bot_miso", bot_name: "Miso", server: "notes", tool: "append", state: "server_changed", created_at: at(-4000), use_count: 3 },
    { id: "sa3", bot_id: "bot_nori", bot_name: "Nori", server: "sheets", tool: "write_row", state: "tool_changed", created_at: at(-5000), use_count: 0 },
    { id: "sa4", bot_id: "bot_mochi", bot_name: "Mochi", server: "mail", tool: "send", state: "tier_changed", created_at: at(-6000), use_count: 1 },
  ],
  remembered: [{ id: "rm1", conversation_id: "dm_mochi", bot_id: "bot_mochi", bot_name: "Mochi", conversation_name: "Mochi", server: "mail", tool: "send", target_kind: "identifier", target_summary: "launch@example.test", expires_at: at(600), use_count: 2 }],
};

export const standing: CatalogSection = {
  id: "standing", number: "16", title: "\"Always allow\" (standing allowances)", context: ["settings-page-body"],
  server: isolated({ "/api/standing-allowances": LISTING, "/api/auto-review-settings": { mode: "auto", review_scope: "all_external_tools" } }),
  states: [
    { id: "permissions-page", kind: "inline", label: "Settings › Permissions: approval mode, Always allowed, Remembered in chats, Advanced", note: "every allowance and the remembered approvals; Revoke on each row", render: () => <PermissionsPage /> },
    { id: "list", kind: "inline", label: "Permissions list: active and voided grants, remembered approvals", render: () => <StandingAllowances /> },
    { id: "empty", kind: "overlay", label: "Permissions list, empty", height: 360, server: isolated({ "/api/standing-allowances": { allowances: [], remembered: [] } }), render: () => <StandingAllowances /> },
    { id: "load-error", kind: "overlay", label: "Permissions list, could not load", height: 360, server: (url, init) => url.pathname === "/api/standing-allowances" ? json({ error: { code: "unavailable", message: "Synthetic: the server is busy" } }, 503) : isolated()(url, init), render: () => <StandingAllowances /> },
    card("offer", "Card offering \"Always allow\"", pendingApproval("dm_mochi", { question_id: "q_offer", question: "Create the calendar event?", approval: { action: "Create a calendar event", target: "calendar.create_event", impact: "Adds one event", standing: { server: "calendar", tool: "create_event" } } }), { context: ["catalog-column"] }),
    card("decided", "Card decided by \"Always allow\"", pendingApproval("dm_mochi", { question_id: "q_decided", ...answered(true, STANDING_ALLOWANCE_ACTOR), approval: { action: "Create a calendar event", target: "calendar.create_event", impact: "Adds one event", standing: { server: "calendar", tool: "create_event" } } }), { context: ["catalog-column"] }),
  ],
};
