export type ConversationKind = "dm" | "group";
export type MessageRole = "user" | "assistant" | "tool";
export type RunStatus = "queued" | "running" | "waiting" | "done" | "failed" | "cancelled" | "interrupted";

export interface ContextUsage {
  run_id: string; conversation_id: string; conversation_name: string; bot_id: string; bot_name: string;
  run_status: RunStatus; model: string; window_tokens: number; window_known: boolean; compact_at: number;
  estimated_input: number; last_input: number; total_input: number; total_output: number;
  compact_count: number; updated_at: string;
}

export interface AgentUsageTotal {
  bot_id: string; bot_name: string; input_tokens: number; output_tokens: number; runs: number; compactions: number;
}

export interface RunHealth {
  days: number;
  since: string;
  runs: number;
  by_status: Record<string, number>;
  failures: { code: string; count: number }[];
  tool_calls: number;
  tool_timeouts: number;
  model_calls: number;
}

export interface UsagePeriod {
  bot_id: string; input_tokens: number; output_tokens: number; requests: number;
  equivalent_usd: number; unpriced_requests: number;
}

export interface UsageCall {
  id: number; bot_id: string; bot_name: string; conversation_name: string; model: string;
  input_tokens: number; output_tokens: number; equivalent_usd: number; price_known: boolean;
  trigger_content: string; occurred_at: string;
  /** "review" = MCP safety reviewer call; absent or "chat" = the Bot's own model. */
  kind?: "chat" | "review";
}

export interface Bot {
  id: string;
  name: string;
  instructions: string;
  /** "default" follows the workspace's global model; any other id is a pin. */
  model: string;
  /** "default": the global effort when following, else the pinned model's default. Empty is legacy "medium". */
  reasoning_effort?: string;
  /** What the Bot executes with now, resolved by the server. */
  effective_model?: string;
  effective_reasoning_effort?: string;
  dm_conversation_id: string;
  created_at: string;
  archived?: boolean;
  /** The account's Primary Assistant: owns the owner's general chores. Exactly one active Bot has it. */
  is_primary?: boolean;
  /** First-run setup chat unfinished (server-derived); the greeting plays once while this holds. */
  onboarding_pending?: boolean;
  /** The Bot's look as stored on the server (shape, pattern, palette; ground from schemaVersion 2); absent until one was chosen. */
  avatar?: { schemaVersion?: number; shape?: string; pattern?: string; palette?: string; ground?: string } | null;
  /** How this Bot's tool calls are decided now: the reviewer ("auto") or a person ("ask"). A Bot with none of its own shows the account's. */
  approval_mode?: "auto" | "ask";
}

export type FollowupMode = "off" | "shadow" | "on";
export type FollowupVerdict = "useful" | "annoying" | "handled";
export interface FollowupAccount {
  max_nudges_per_day: number;
  quiet_start: string;
  quiet_end: string;
  weekend_min_importance: number;
  digest_weekday: string;
  digest_time: string;
  daily_budget_usd: number;
}
export interface FollowupBotSettings { bot_id: string; mode: FollowupMode; source_chat: boolean; source_email: boolean }
export interface FollowupLoop {
  id: string;
  bot_id: string;
  bot_name: string;
  source: "chat" | "email";
  kind: "awaiting_other" | "owner_promise" | "owner_reminder";
  topic: string;
  counterparty_name?: string;
  category: string;
  importance: number;
  band: "nudge" | "digest";
  expected_by: string;
  suggested_next?: string;
  quote?: string;
  resolution_phrases: string[];
  state: string;
  verdict?: FollowupVerdict | "";
  created_at: string;
}
export interface FollowupOverview {
  account: FollowupAccount;
  primary_bot_id: string;
  delivery_available: boolean;
  budget_paused: boolean;
  model_configured: boolean;
  day: string;
  bots: (FollowupBotSettings & { name: string; is_primary: boolean; last_sweep_at?: string })[];
  stats: { sweeps: number; loops_created: number; rejected_invalid: number; rejected_band: number; merged: number; spent_usd: number; would_nudge: number; would_digest: number; useful: number; annoying: number; handled: number };
  loops: FollowupLoop[];
}

export interface Conversation {
  /** Server-stored sidebar placement: pin_order is the 1-based pinned slot (0 = not pinned), sort_order the 1-based manual list slot (0 = never placed by hand). */
  pinned?: boolean;
  pin_order?: number;
  sort_order?: number;
  /** Unix ms of the last hand placement: activity newer than this lifts the row back to the top (0 = never placed). */
  placed_at?: number;
  unread_count?: number;
  task_state?: {
    status: "executing" | "needs_attention" | "waiting" | "failed" | "completed" | "cancelled" | "finishing" | "expired";
    run_id?: string;
    question_id?: string;
    draft_id?: string;
    draft_status?: "pending" | "sending" | "sent" | "declined" | "unknown";
    draft_demo?: boolean;
    result_message_id?: string;
    failure_reason?: string;
    failure_code?: string;
    can_retry?: boolean;
  };
  read_seq?: number;
  id: string;
  kind: ConversationKind;
  name: string;
  bot_id?: string;
  bot_ids: string[];
  last_user_message_at?: string;
  working_bot_ids?: string[];
  updated_at: string;
  last_message?: {
    id: string;
    seq: number;
    role: MessageRole;
    kind?: string;
    sender_bot_id?: string;
    content: string;
    created_at: string;
    internal?: boolean;
  };
  archived?: boolean;
  user_visible?: boolean;
  project_id?: string;
}

export interface Message {
  id: string;
  conversation_id: string;
  seq: number;
  role: MessageRole;
  kind?: "notice" | "forward_result" | "message_ref" | "user_message" | "scheduled_task" | "ui_card" | "progress" | "segment" | "internal";
  /** The Bot's own card data for its answer: key facts and follow-ups it proposed. Absent when it proposed none. */
  result?: { outcome?: "done" | "blocked" | "delegated" | "pending"; facts?: { label: string; value: string }[]; follow_ups?: string[] };
  card?: { type: "text" | "mail" | "ui"; spec?: unknown; title?: string; body: string; from?: string; to?: string; subject?: string; summary?: string; received_at?: string; source?: string };
  sender_bot_id?: string;
  sender_bot_name?: string;
  run_id?: string;
  /** The sender's retry identity, present on a person's own messages. The server echoes it so an optimistic copy can be matched. */
  client_message_id?: string;
  /** A person's message sent while the addressed Bot was working: "queued" until the run reads it at its next step, then "read"; "dropped" when the run ended (Stop all) without reading it. "sending_now" is client only. Absent for ordinary messages. */
  delivery?: "queued" | "sending_now" | "read" | "dropped";
  /** The part (a task with a parent) this message of its holder belongs to; the timeline folds it under the parent's card. */
  task_id?: string;
  /** Client only: this message has not been stored by the server (yet). It never comes from the API. */
  local?: { state: "sending" | "retrying" | "failed"; error?: string; /** Why it failed: drives the line under the bubble and whether the app tries again by itself. */ reason?: import("./outbox").FailReason; /** The app already tried again on its own once (so it does not loop). */ auto?: boolean };
  notice?: {
    type: string;
    /** Why a "resume" notice was posted, e.g. "restart". */
    reason?: string;
    /** The task a "resume" notice with reason "task" picks up again. */
    task_title?: string;
    from_bot_id: string;
    to_bot_id: string;
    to_bot_ids?: string[];
    target_conversation_id: string;
    target_run_id: string;
    target_run_ids?: string[];
    target_name?: string;
    target_bot_ids?: string[];
    /** A "command_exit" notice: the terminal and, when the process ended, its exit code. */
    terminal_id?: string;
    exit_code?: number;
    /** A "settings_change" notice: the change to undo, the setting's catalog key and the bounded old and new text. */
    change_id?: string;
    setting_key?: string;
    label_key?: string;
    old_value?: string;
    new_value?: string;
    revertable?: boolean;
    reverted?: boolean;
  };
  content: string;
  reactions?: Reaction[];
  attachments?: Attachment[];
  created_at: string;
}

export interface Reaction {
  emoji: string;
  actor_type: "user" | "bot";
  actor_id?: string;
  created_at: string;
}

export interface Attachment {
  id: string;
  conversation_id: string;
  message_id?: string;
  name: string;
  mime: string;
  size: number;
  created_at: string;
  /** Set once retention deleted the file; the card says so. */
  expired_at?: string;
  /** Name of the Bot that kept the file from automatic deletion. */
  kept_by?: string;
  /** Client only: the file is still on this device on its way up (optimistic send). `progress` is 0..1; `key` is the stable tile identity. */
  pending?: { progress: number; failed?: boolean };
  /** Client only: the tile's identity from selection to the server's copy, so the swap from local to uploaded replays nothing. */
  clientKey?: string;
}

export interface StreamDraft {
  seq?: number;
  run_id: string;
  conversation_id: string;
  bot_id: string;
  message_id: string;
  content: string;
  status: "active" | "done" | "cancelled";
  revision: number;
  created_at: string;
  updated_at: string;
}

export type ScheduleKind = "once" | "interval" | "daily" | "weekly";
export const WEEKDAYS = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"] as const;
export type Weekday = (typeof WEEKDAYS)[number];
export type ScheduleStatus = "active" | "paused" | "completed" | "deleted";

export interface Schedule {
  id: string;
  title?: string;
  description?: string;
  created_by?: "user" | "bot";
  conversation_id: string;
  bot_id: string;
  content: string;
  kind: ScheduleKind;
  timezone: string;
  next_at_utc: string;
  interval_seconds?: number;
  daily_time?: string;
  weekdays?: Weekday[];
  status: ScheduleStatus;
  last_run_id?: string;
  execution_status?: RunStatus;
  created_at: string;
  updated_at: string;
  conversation_name?: string;
  conversation_kind?: ConversationKind;
  bot_name?: string;
  conversation_archived?: boolean;
  bot_archived?: boolean;
}

export type WorkStatus = "todo" | "in_progress" | "blocked" | "review" | "input_required" | "done" | "cancelled" | "failed";
export type WorkChecklistItem = {
  id: string; text: string; status: "open" | "done" | "skipped" | "blocked"; reason?: string; updated_at?: string;
  /** A plan item stands for a task the lead gave: the task, its holder, its state, its deadline and the one line its holder keeps. */
  task_id?: string; bot_id?: string; bot_name?: string; task_status?: WorkStatus; deadline_at?: string; progress_line?: string;
};
export type WorkWait = { id: string; kind: "bot_post" | "task_result" | "human_answer" | "command_exit" | "timer"; target?: string; target_name?: string; mode: "any" | "all"; group_id: string; deadline_at: string; note?: string };
export type TaskImpact = { given_tasks: number; held_tasks: number; open_waits: number };
export interface WorkExecution {
  id: string;
  work_item_id: string;
  root_run_id: string;
  status_run_id: string;
  status: RunStatus;
  active: boolean;
  error?: string;
  error_code?: string;
  result?: string;
  result_code?: string;
  result_message_id?: string;
  created_at: string;
  updated_at: string;
}

export interface WorkItem {
  id: string;
  conversation_id: string;
  conversation_name?: string;
  conversation_archived?: boolean;
  bot_archived?: boolean;
  bot_id: string;
  bot_name?: string;
  kind: "goal" | "task";
  title: string;
  description: string;
  status: WorkStatus;
  parent_goal_id?: string;
  created_at: string;
  updated_at: string;
  completed_at?: string;
  execution?: WorkExecution;
  assigner_kind?: "user" | "bot" | "self";
  assigner_bot_id?: string;
  assigner_bot_name?: string;
  root_task_id?: string;
  parent_task_id?: string;
  origin_run_id?: string;
  assignee_run_id?: string;
  work_conversation_id?: string;
  spec_version?: number;
  result_message_id?: string;
  result_based_on_version?: number;
  result_summary?: string;
  depends_on?: string[];
  stall_count?: number;
  merged_into?: string;
  message_count?: number;
  closed_at?: string;
  checklist?: WorkChecklistItem[];
  waiting_on?: WorkWait[];
  /** The contract of a delegated part, and the one line its holder keeps. */
  result_format?: string;
  limits?: string;
  deadline_at?: string;
  progress_line?: string;
  /** The message where this task, as the lead of a plan, gave its parts: its card sits right after it. */
  plan_message_id?: string;
  /** When the holder claimed the task (claim_task); absent until it does. */
  claimed_at?: string;
  /** Task continuity: a paused task has interrupted_at set and waits for the Bot (auto_resume) or for the person. */
  source?: "user_request" | "schedule_occurrence";
  source_run_id?: string;
  interrupted_at?: string;
  resume_count?: number;
  auto_resume?: boolean;
}

export type ToolActivityStatus = "queued" | "running" | "completed" | "failed" | "interrupted";

export interface ToolActivity {
  conversation_id: string;
  bot_id: string;
  run_id: string;
  call_id: string;
  name: string;
  arguments: string;
  result: string;
  outcome?: { status: string; code: string; execution_certainty: string; message: string; next_action: string; attempts?: number; retry_limit?: number; repair_limit?: number };
  status: ToolActivityStatus;
  truncated: boolean;
  started_at: string;
  updated_at: string;
  /** List responses cut long results to a preview; result_bytes is the stored length. */
  result_preview?: boolean;
  result_bytes?: number;
}

export interface ToolActivityRunSummary {
  run_id: string;
  bot_id: string;
  tool_count: number;
  completed_count: number;
  failed_count: number;
  interrupted_count: number;
  pending_count: number;
  expired_count?: number;
  skipped_count?: number;
  started_at: string;
  updated_at: string;
}

export interface ToolActivityDetailPage {
  activities: ToolActivity[];
  tool_count: number;
  has_more: boolean;
}

/** GET /api/runs/{id}/context: what a run's first model call received, part by part (D53). */
export interface RunContextPart {
  kind: string;
  label?: string;
  role?: string;
  chars: number;
  tokens: number;
  text?: string;
  text_dropped?: boolean;
  redactions?: number;
  on_demand?: boolean;
  message?: { id?: string; kind?: string; sender?: string; created_at?: string; gisted?: boolean; trimmed?: boolean; images?: number; request?: boolean };
  items?: { name: string; chars: number; tokens: number }[];
}

export interface RunContextSnapshot {
  version: number;
  run_id: string;
  conversation_id: string;
  bot_id: string;
  model?: string;
  captured_at: string;
  parts: RunContextPart[];
  history: { considered: number; included: number; skipped: number; skipped_by_summary: number; earlier_unfetched?: boolean };
  totals: { chars: number; tokens: number; on_demand_chars: number; on_demand_tokens: number; dropped_texts: number; by_kind: { kind: string; parts: number; chars: number; tokens: number }[] };
}

export interface Run {
  id: string;
  conversation_id: string;
  bot_id: string;
  status: RunStatus;
  error?: string;
  failure?: { code: "connection_interrupted" | "execution_failed" | "no_final_answer" | "budget_exhausted" | "approval_expired" | "model_unconfigured" | "model_auth_invalid" | "model_quota_exhausted" | "org_resource_missing" | "own_models_not_allowed" | "provider_auth_failed" | "provider_quota_exhausted" | "tool_stuck" | "resumed_repeatedly" | "spend_cap_reached" | "model_content_flagged"; source: "runtime"; count?: number; /** The provider flagged the automatic re-send too (model_content_flagged). */ auto_retried?: boolean; message: string };
  /** Cancellation fences writes immediately. Cleanup can still be pending or an effect uncertain. */
  stop_state?: "stopping" | "unknown";
  stop_reason?: "approval_expired";
  finishing_reason?: "approval_expired";
  parent_run_id?: string;
  model?: string;
  kind?: string;
  origin_conversation_id?: string;
  trigger_message_id?: string;
  queue_seq?: number;
  /** The task this run left paused when a person's message took the Bot away from it. */
  paused?: string;
  /** The folded strip of the run's screen work, made by the server when the run ends (work trace). */
  trace?: { attachment_id: string; tiles: number; steps: number; created_at: string };
  /** The Bot's own step list for this run (update_plan); the pinned card shows it while the run works. */
  plan?: RunPlan;
  created_at: string;
  updated_at: string;
}

/** A picture the step made or used: a capture of the Bot's screen, an image file of the answer, or an image the Bot viewed. */
export interface PlanStepImage { id: string; kind: "capture" | "file" | "viewed" }
/** One step of a Bot's step list. The id stays while the step keeps its text or its place. */
export interface PlanStep { id: string; text: string; status: "pending" | "in_progress" | "done"; images?: PlanStepImage[] }
/** A run's step list (`run_plan` event, `Run.plan`). A higher version is newer; an empty list is a cleared plan. */
export interface RunPlan {
  run_id: string;
  conversation_id: string;
  bot_id: string;
  steps: PlanStep[];
  version: number;
  /** False once the run answered, the person stopped the work, or a later run took the list over. */
  open: boolean;
  /** blocked: the answer named what stops the work. */
  closed?: "answered" | "blocked" | "stopped" | "passed" | "replaced";
  inherited_from?: string;
  updated_at: string;
}

export interface MemoryInput { title: string; description: string; content: string; }
export type ContentPatch = Partial<MemoryInput> & { expected?: Partial<MemoryInput> };
/** How far a memory reaches: this Bot only, every Bot, or the group it was written in. */
export type MemoryScope = "bot" | "shared" | "group";
export type MemoryPatch = ContentPatch & { scope?: "bot" | "shared" };
/** PATCH /api/schedules/{id}: content fields plus optional timing, with the timing it was opened against. */
export type SchedulePatchInput = ContentPatch & {
  kind?: ScheduleKind; run_at?: string; interval_seconds?: number; daily_time?: string; weekdays?: Weekday[]; timezone?: string;
  expected_timing?: { kind?: ScheduleKind; timezone?: string; interval_seconds?: number; daily_time?: string; weekdays?: Weekday[]; next_at_utc?: string };
};

export interface Memory {
  id: string;
  title?: string;
  description?: string;
  conversation_id: string;
  bot_id?: string;
  content: string;
  revision: number;
  created_at: string;
  updated_at: string;
  scope: MemoryScope;
  /** The turn that caused a Bot's save; absent for what the person typed. */
  source_message_id?: string;
  source_run_id?: string;
}

/** One row of GET /api/memories: the memory plus whose it is and where it came from. */
export interface MemoryEntry extends Memory {
  bot_name?: string;
  conversation_name?: string;
  conversation_kind?: "dm" | "group";
  origin: "user" | "bot_stated" | "bot_inferred";
  source_excerpt?: string;
  source_at?: string;
}

/** One row of GET /api/commitments: a cross-session promise the Bot carries. */
export interface Commitment {
  id: string;
  bot_id: string;
  conversation_id?: string;
  title: string;
  detail?: string;
  status: "open" | "done" | "dropped";
  next_followup_at?: string;
  created_at: string;
  updated_at: string;
  closed_at?: string;
}

/** GET /api/computer/capabilities, and `computer` in GET /api/config. */
export interface ComputerCapability {
  /** "none": the server runs without a computer; "kvm": the Firecracker Worker. */
  backend: "none" | "kvm";
  /** A computer is attached (its live state still comes from the computer info endpoint). */
  available: boolean;
  /** This account's computer is attached (same as `available`). Absent on an older server. */
  attached?: boolean;
  /** Whether this server can run a computer at all, attached or not. Attach and detach surfaces follow it; computer tools follow `backend`. Absent on an older server: use `backend`. */
  host_backend?: "none" | "kvm";
  /** shell, files, browser, desktop, desktop_stream, terminal, hibernate, mcp_runner, oauth_bridge, secret_sink, resources. */
  capabilities: string[];
  /** True unless the server runs with TOFI_PERSONAL_COMPUTERS=0: the "Other devices" page and its pairing routes. */
  personal_computers?: boolean;
}

/** One capability of this account as `GET /api/config` reports it: who serves it, never the organization's key. */
export interface CapabilityView {
  mode: string;
  /** `own` the person's resource, `organization` provided by the administrator, `none` off. */
  source: "own" | "organization" | "none";
  /** The Bot computer source when provided: `vm` or `e2b`. */
  via?: "vm" | "e2b" | "";
  /** `ai_models` only: the person's own model sources (the ChatGPT sign-in) may be used beside the organization's. Absent on an older server: provided is exclusive. */
  own_allowed?: boolean;
}
export type CapabilityId = "ai_models" | "computer" | "web_search" | "web_fetch";
export type CapabilitiesView = Record<CapabilityId, CapabilityView>;

export interface Config {
  /** Absent on a server that predates the capability field: treat as a computer being present. */
  computer?: ComputerCapability;
  /** Organization policy per capability (user groups). Absent on a server without it: everything is the person's own. */
  capabilities?: CapabilitiesView;
  /** True when any model provider (Codex, OpenAI or Claude) is configured. */
  model_configured: boolean;
  /** True when a transcription credential exists (ChatGPT sign-in, OpenAI key or a server key); the composer mic follows it. */
  dictation_configured?: boolean;
  default_model: string;
  /** First configured provider; kept for compatibility. */
  provider: string;
}

export type ModelProviderID = "codex" | "openai" | "anthropic" | "compatible";

/** One model provider as GET /api/providers reports it. Keys are never returned. */
export interface ModelProviderStatus {
  id: ModelProviderID;
  label: string;
  kind: "oauth" | "api_key" | "endpoint";
  configured: boolean;
  /** Codex only. */
  status?: "connected" | "needs_reconnect" | "disconnected";
  /** API-key providers only, e.g. "…abcd". */
  key_hint?: string;
  /** First four characters of a long key; shown before the dots, never more. */
  key_prefix?: string;
  /** RFC3339, or "" when never verified. */
  verified_at?: string;
  error?: string;
  /** OpenAI-compatible endpoint only: its base URL and the model IDs typed by hand. */
  base_url?: string;
  models?: string[];
  /** Whose credential serves the provider. `organization` entries carry no hint, prefix or address. */
  source?: "own" | "environment" | "organization";
}

/** What the OpenAI-compatible card sends: the key stays empty to keep the saved one for the same address. */
export interface CompatEndpointInput { base_url: string; key?: string; models?: string[] }
export interface CompatListedModel { id: string; context_window?: number }

export interface ModelOption {
  id: string;
  name: string;
  /** Absent on older servers; inferred from the id then. */
  provider?: ModelProviderID;
  reasoning_efforts: string[];
  default_reasoning: string;
}

export interface ModelCatalog {
  models: ModelOption[];
  source: string;
  warning?: string;
}

export interface EventEnvelope {
  conversation_id: string;
  bot?: Bot;
  [key: string]: unknown;
}

export type WorkspaceEventScope = "bots" | "groups" | "config";

/** Workspace events carry only an invalidation scope and its durable revision. */
export interface WorkspaceEventEnvelope {
  scope: WorkspaceEventScope;
  revision: number;
}

/** The server watchdog's view of the shared computer (GET /api/computers/firecracker/info). */
export type ComputerHealth = { state: "healthy" | "suspect" | "restarting" | "unresponsive" | "unknown"; failures?: number; restarts?: number; restarted_at?: string; next_restart_at?: string };

/** One source in a web search or web fetch chain (`GET /api/web-tools`). */
export interface WebSourceEntry {
  id: string;
  label: string;
  kind: "native" | "builtin" | "api" | "self_hosted" | "computer";
  paid: boolean;
  /** Always available and always first: not reordered, not switched off. */
  fixed: boolean;
  enabled: boolean;
  status: "ready" | "needs_key" | "needs_address" | "error" | "always" | "off" | "limit";
  /** Calls booked in the last 24 hours (paid sources only). */
  used_today?: number;
  /** A stable code (auth_failed, quota_exceeded, blocked, empty_content, needs_javascript, network, not_configured). */
  error_code?: string;
  key_hint?: string;
  zone?: string;
  base_url?: string;
  /** `organization` when the source is the organization's: it never shows a key, zone or address. Absent otherwise. */
  source?: string;
  fields?: ("key" | "zone" | "base_url")[];
  testable: boolean;
  tested_at?: string;
}

export interface WebToolsView {
  enabled: boolean;
  computer: boolean;
  search: WebSourceEntry[];
  fetch: WebSourceEntry[];
  search_offered: boolean;
  /** Daily cap per paid source; -1 means no cap. */
  limits?: { search: number; fetch: number };
  test?: { id: string; ok: boolean; code: string };
  /** The policy mode of each chain: `own` is managed by the person; `provided`, `off` and `builtin` are not. */
  managed?: { search: string; fetch: string };
}

/** GET /api/search. Offsets are UTF-16 units into the string they belong to (`name` or `snippet`). */
export interface SearchChatHit { id: string; kind: ConversationKind; name: string; bot_id?: string; updated_at: string; match_start: number; match_len: number }
export interface SearchMessageHit { id: string; conversation_id: string; conversation_name: string; conversation_kind: ConversationKind; seq: number; role: string; sender_bot_id?: string; created_at: string; snippet: string; match_start: number; match_len: number }
export interface SearchResults { query: string; chats: SearchChatHit[]; messages: SearchMessageHit[] }

/** One line of Settings > Maintenance > Changes by Bots: a setting a Bot changed through the settings tool. */
export interface SettingsChangeRow {
  id: string;
  at: string;
  actor_kind: "bot" | "user" | "revert";
  bot_id?: string;
  bot_name?: string;
  key: string;
  label_key?: string;
  target_name?: string;
  old_value: string;
  new_value: string;
  risk: string;
  revertable: boolean;
  reverted_by?: string;
}
