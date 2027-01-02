import type { Run, ToolActivity } from "../types";
import type { DesktopOwnership } from "../desktopPresence";

type Mode = "browser" | "desktop";
export type ComputerSession = {
  run: Run; mode: Mode; elapsed: number; end: number; running: boolean; live: boolean; key: string;
};

// The Playwright and accessibility engines use their own names. Booting Chrome
// via desktop.start is not an instruction to show the whole desktop.
function modeFor(tool: ToolActivity): Mode | undefined {
  if (tool.name.startsWith("browser_")) return "browser";
  if (["desktop_list_apps", "desktop_get_app_state", "desktop_click", "desktop_set_value", "desktop_type_text", "desktop_press_key"].includes(tool.name)) return "desktop";
  if (!["computer_browser", "computer_desktop", "computer_action"].includes(tool.name)) return;
  try {
    const args = JSON.parse(tool.arguments);
    if (args.computer_id != null && args.computer_id !== "firecracker") return;
    if (typeof args.action !== "string") return;
    if (args.action.startsWith("browser.")) return "browser";
    if (args.action.startsWith("desktop.") && !["desktop.start", "desktop.stop", "desktop.trace"].includes(args.action)) return "desktop";
  } catch { /* Incomplete or malformed arguments cannot identify a computer. */ }
}

/**
 * A Bot is driving a Mac's real desktop in this conversation right now: a
 * running computer_desktop/computer_action call that names a Mac. The header
 * shows it even with the panel closed, so work on the person's own machine
 * is never invisible. (A call without computer_id may also land on a Mac
 * when the Mac comes first in the run's order; the recorded arguments do not
 * say where it went, so only a named Mac counts here.)
 */
export function macDesktopWorking(conversation: string | undefined, tools: ToolActivity[]): boolean {
  if (!conversation) return false;
  return tools.some(tool => {
    if (tool.conversation_id !== conversation || tool.status !== "running") return false;
    if (!["computer_desktop", "computer_action"].includes(tool.name)) return false;
    try {
      const args = JSON.parse(tool.arguments);
      if (typeof args.computer_id !== "string" || !args.computer_id || args.computer_id === "firecracker") return false;
      const action = typeof args.action === "string" ? args.action.replace(/^desktop\./, "") : "";
      return ["capture", "click", "double_click", "triple_click", "move", "drag", "scroll", "type", "key"].includes(action);
    } catch { return false; }
  });
}

/** Consecutive actions in one mode form a session. The desktop lease is the
 * live signal between calls. Count the union of the server tool intervals,
 * excluding gaps such as waiting for the person to sign in. */
export function computerSessions(conversation: string | undefined, runs: Run[], tools: ToolActivity[], owner: DesktopOwnership["owner"]) {
  const sessions: ComputerSession[] = [];
  if (!conversation) return sessions;
  const byId = new Map(runs.filter(r => r.conversation_id === conversation).map(r => [r.id, r]));
  const last = new Map<string, ComputerSession>();
  for (const tool of tools.filter(item => byId.has(item.run_id)).sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at))) {
    const run = byId.get(tool.run_id);
    if (!run || tool.conversation_id !== conversation || run.bot_id !== tool.bot_id || tool.status === "queued") continue;
    const mode = modeFor(tool);
    if (!mode) continue;
    const start = Date.parse(tool.started_at), end = Date.parse(tool.updated_at);
    if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) continue;
    let current = last.get(run.id);
    if (!current || current.mode !== mode) {
      current = { run, mode, elapsed: 0, end: start, running: false, live: false, key: run.id + "/" + tool.call_id };
      sessions.push(current);
      last.set(run.id, current);
    }
    current.elapsed += Math.max(0, end - Math.max(current.end, start));
    current.running ||= tool.status === "running";
    current.end = Math.max(current.end, end);
  }
  const live = owner && last.get(owner.run_id);
  if (live && owner.kind === "bot" && owner.bot_id === live.run.bot_id && owner.conversation_id === conversation && live.run.status === "running") live.live = true;
  return sessions;
}
