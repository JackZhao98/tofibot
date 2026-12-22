import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { openUiModules } from "./ui-modules.mjs";

const modules = await openUiModules();
try {
  const { applyInbox, clearReadRunSignal, expectedSteerRun } = await modules.load("/src/messageDelivery.ts");
  const dm = { id: "dm", kind: "dm", bot_id: "b" };
  const active = { id: "original", conversation_id: "dm", bot_id: "b", status: "running" };
  assert.equal(expectedSteerRun(dm, [active]), active.id);
  assert.equal(expectedSteerRun(dm, [{ ...active, status: "waiting" }]), active.id);
  assert.equal(expectedSteerRun({ ...dm, kind: "group" }, [active]), undefined);
  assert.equal(expectedSteerRun(dm, [active, { ...active, id: "another" }]), undefined);
  for (const patch of [{ status: "done" }, { status: "queued" }, { kind: "schedule" }, { kind: "triage" }, { bot_id: "other" }, { conversation_id: "other" }, { finishing_reason: "approval_expired" }]) {
    assert.equal(expectedSteerRun(dm, [{ ...active, ...patch }]), undefined);
  }
  const signals = { a: { thinking: "old", retryUntil: 1000 }, b: { thinking: "other" } };
  assert.deepEqual(clearReadRunSignal(signals, { run_id: "a", state: "read" }), { b: signals.b });
  for (const state of ["queued", "withdrawn", "dropped"]) {
    assert.equal(clearReadRunSignal(signals, { run_id: "a", state }), signals, "only delivery can clear the previous attempt's status");
  }
  const list = [{ id: "a", delivery: "queued" }, { id: "b" }];
  const read = applyInbox(list, { message_id: "a", state: "read" });
  assert.equal(read[0].delivery, "read");
  assert.equal(read[1], list[1], "other messages keep their identity");
  assert.equal(applyInbox(read, { message_id: "a", state: "queued" })[0].delivery, "read", "a late queued never undoes read");
  assert.equal(applyInbox(list, { message_id: "missing", state: "read" })[0], list[0], "an unknown message changes nothing");
  assert.equal(applyInbox(list, { message_id: "a", state: "bogus" }), list, "an unknown state changes nothing");
  assert.equal(applyInbox([list[1]], { message_id: "b", state: "queued" })[0].delivery, "queued");

  // A restored send keeps its original target even after the visible run
  // changes. A 409 is recoverable by editing, never by silently retargeting.
  const { readOutbox, retryable, entryMessage } = await modules.load("/src/outboxActions.ts");
  const { writeOutbox } = await modules.load("/src/outbox.ts");
  const { createOutboxController } = await modules.load("/src/outboxController.ts");
  const { SendFailure } = await modules.load("/src/SendFailure.tsx");
  const saved = new Map();
  globalThis.localStorage = { getItem: key => saved.get(key), setItem: (key, value) => saved.set(key, value), removeItem: key => saved.delete(key) };
  globalThis.window = new EventTarget();
  globalThis.requestAnimationFrame = () => 0;
  const entry = { conversationId: dm.id, expectedRunId: active.id, clientMessageId: "client", createdAt: new Date().toISOString(), plain: "Keep it.", content: "Keep it.", attachments: [{ key: "file", id: "uploaded", name: "a.txt" }] };
  writeOutbox("test", [entry]);
  const entries = readOutbox("test");
  let bubbles = [entryMessage(entries[0], 1)];
  let draft = { content: "", attachments: [] };
  const posts = [];
  const context = {
    outbox: { current: entries }, outboxKey: { current: "test" }, payloads: { current: new Map() },
    helpers: { errorText: e => e.code, dropPreview() {} },
    patch: (_, update) => { bubbles = update(bubbles); },
    updateDraft: (_, update) => { draft = update(draft); },
    api: { sendMessage: async (_, body) => { posts.push(body); throw { status: 409, code: "steer_target_changed" }; } },
  };
  const controller = createOutboxController(() => context);
  await controller.retrySend("client");
  assert.deepEqual(posts, [{ content: entry.content, expected_run_id: active.id, client_message_id: "client", attachment_ids: ["uploaded"] }]);
  const failed = bubbles[0].local;
  assert.equal(failed.reason, "steer_target_changed");
  assert.equal(retryable(failed.reason), false);
  assert.equal(readOutbox("test")[0].reason, failed.reason);
  controller.autoRetry();
  await controller.retrySend("client");
  assert.equal(posts.length, 1);
  const markup = renderToStaticMarkup(createElement(SendFailure, { receipt: failed, onRetry() {}, onEdit() {}, onDelete() {} }));
  assert.match(markup, /send-receipt-hint/);
  assert.match(markup, /send-receipt-edit/);
  assert.doesNotMatch(markup, /send-receipt-retry/);
  await controller.editUnsent("client");
  assert.equal(draft.content, entry.plain);
  assert.equal(draft.attachments[0].id, "uploaded");
  assert.equal(bubbles.length, 0);
  assert.equal(readOutbox("test").length, 0);
  console.log("message delivery ok");
} finally {
  await modules.close?.();
}
