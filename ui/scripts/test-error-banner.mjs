import assert from "node:assert/strict";
import { viteCacheDir } from "./lib/vite-cache.mjs";
import { fileURLToPath } from "node:url";
import { dirname } from "node:path";
import { createServer } from "vite";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";

// P0-4: account-level faults consolidate to one banner above the composer and one kept card in the
// conversation; the per-request error, history loading and status reads share that single slot.
const ui = dirname(dirname(fileURLToPath(import.meta.url)));
const server = await createServer({ cacheDir: viteCacheDir(), configFile: false, root: ui, server: { middlewareMode: true, hmr: false, ws: false }, logLevel: "error" });
try {
  const i18n = await server.ssrLoadModule("/src/i18n/index.ts");
  await i18n.i18nReady; await i18n.loadLanguage("en"); await i18n.setLanguage("zh-CN");
  const p = await server.ssrLoadModule("/src/taskIssuePresentation.ts");
  const { ChatErrorBanner, pickChatErrorSlot } = await server.ssrLoadModule("/src/chat/ChatErrorBanner.tsx");
  const { TaskRunBlock } = await server.ssrLoadModule("/src/TaskRunBlock.tsx");
  await (await server.ssrLoadModule("/src/lazyPanels.tsx")).whenPanelLoaded("taskActivity");

  const at = minute => `2026-10-05T10:${String(minute).padStart(2, "0")}:00Z`;
  const failed = (id, minute, code) => ({
    id, conversation_id: "synthetic-chat", bot_id: "synthetic-bot", status: "failed",
    trigger_message_id: `request-${id}`, model: "codex-gpt-6-sol",
    failure: { code, source: "runtime", message: "synthetic" }, created_at: at(minute), updated_at: at(minute),
  });
  const entry = run => ({ run, issue: p.presentTaskIssue({ run, recordsComplete: true }) });

  // Three sign-in failures, then a quota failure, then an ordinary failure.
  const runs = [failed("auth-1", 1, "model_auth_invalid"), failed("auth-2", 2, "model_auth_invalid"), failed("auth-3", 3, "model_auth_invalid"), failed("quota-1", 4, "model_quota_exhausted"), failed("plain-1", 5, "execution_failed")];
  const folded = p.consolidateGlobalIssues(runs.map(entry), runs);
  assert.deepEqual([...folded.foldedRunIds].sort(), ["auth-1", "auth-2"], "earlier same-kind attempts fold away");
  assert.equal(folded.keptCounts.get("auth-3"), 3, "the kept card carries the group size");
  assert.equal(folded.keptCounts.get("quota-1"), 1);
  assert.equal(folded.banner.kind, "model_quota", "the banner carries the newest still-current fault, once");
  assert.equal(folded.banner.count, 1);
  assert.ok(!folded.foldedRunIds.has("plain-1"), "ordinary failures are not consolidated");
  console.log("PASS 1: same-kind attempts fold to the newest card; one banner for the newest current fault");

  // A later finished run is the evidence the account works again: no banner, history still folded.
  const recovered = [...runs, { ...failed("done-1", 6, "execution_failed"), status: "done", failure: undefined }];
  const after = p.consolidateGlobalIssues(runs.map(entry), recovered);
  assert.equal(after.banner, undefined, "no banner once a later run finished");
  assert.deepEqual([...after.foldedRunIds].sort(), ["auth-1", "auth-2"], "folding is historical and stays");
  // A run still working does not clear the banner.
  const working = [...runs, { ...failed("live-1", 6, "execution_failed"), status: "running", failure: undefined }];
  assert.equal(p.consolidateGlobalIssues(runs.map(entry), working).banner.kind, "model_quota");
  console.log("PASS 2: banner clears only when a later run finishes");

  // Slot priority: latest action > account fault > boundary > history > status; proxy notice hides the error.
  const globalIssue = { issue: entry(runs[2]).issue, count: 3 };
  const base = { error: "", proxyChallenged: false, globalIssue: null, boundaryError: false, historyError: "", statusError: false };
  assert.equal(pickChatErrorSlot({ ...base, error: "send failed", globalIssue, historyError: "older" }).kind, "error");
  assert.equal(pickChatErrorSlot({ ...base, error: "send failed", proxyChallenged: true, globalIssue }).kind, "global", "proxy notice suppresses the per-request error");
  assert.equal(pickChatErrorSlot({ ...base, globalIssue, boundaryError: true, historyError: "older", statusError: true }).kind, "global");
  assert.equal(pickChatErrorSlot({ ...base, boundaryError: true, historyError: "older", statusError: true }).kind, "boundary");
  assert.equal(pickChatErrorSlot({ ...base, historyError: "older", statusError: true }).kind, "history");
  assert.equal(pickChatErrorSlot({ ...base, statusError: true }).kind, "status");
  assert.equal(pickChatErrorSlot(base), null);
  console.log("PASS 3: one slot, by priority");

  const handlers = { onDismissError: () => {}, onRetryBoundary: () => {}, onRetryHistory: () => {}, loadingOlder: false, onRefreshStatus: () => {} };
  const bannerHtml = renderToStaticMarkup(createElement(ChatErrorBanner, { slot: { kind: "global", ...globalIssue }, ...handlers }));
  assert.ok(bannerHtml.includes("模型账户登录已失效"), bannerHtml);
  assert.ok(bannerHtml.includes("因这一原因停止的尝试：3 次"), bannerHtml);
  assert.ok(bannerHtml.includes("详情"), "details entry is kept");
  assert.ok(bannerHtml.includes("打开 Codex 设置"), "the sign-in route is kept");
  assert.equal((bannerHtml.match(/tb-banner--error/g) || []).length, 1, "exactly one banner");
  const errorHtml = renderToStaticMarkup(createElement(ChatErrorBanner, { slot: { kind: "error", message: "send failed" }, ...handlers }));
  assert.ok(errorHtml.includes("error-banner") && errorHtml.includes("send failed") && errorHtml.includes("关闭"), errorHtml);
  const historyHtml = renderToStaticMarkup(createElement(ChatErrorBanner, { slot: { kind: "history", message: "offline" }, ...handlers }));
  assert.ok(historyHtml.includes("history-error") && historyHtml.includes("重试"), historyHtml);
  console.log("PASS 4: banner keeps title, count, details and the sign-in action; error/history keep their hooks");

  // The stream: a folded attempt draws no card; the kept one notes the fold.
  const request = { id: "request-auth-3", conversation_id: "synthetic-chat", role: "user", content: "hi", seq: 1, created_at: at(3) };
  const block = props => renderToStaticMarkup(createElement(TaskRunBlock, {
    owner: p.buildTaskOwners([runs[2]], [request], [], [])[0],
    tools: [], questions: [], drafts: [], messages: [request], summaries: [], details: {},
    onOpenTools: () => {}, onRefresh: async () => {}, renderQuestion: () => null, renderDraft: () => null, ...props,
  }));
  assert.ok(!block({ hideIssue: true }).includes("task-issue-card"), "folded attempt draws no card");
  const kept = block({ foldedIssueCount: 3 });
  assert.ok(kept.includes("task-issue-card") && kept.includes("已折叠到这一条（共 3 次）"), kept);
  console.log("PASS 5: folded card hidden, kept card notes the fold");
} finally {
  await server.close();
}
