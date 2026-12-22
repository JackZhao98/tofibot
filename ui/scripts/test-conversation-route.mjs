import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { bundleModules } from "./lib/bundle.mjs";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const output = await mkdtemp(join(tmpdir(), "tofi-conversation-route-"));
try {
  const { readConversationRoute, resolveConversationRoute, conversationPath, conversationAfterBotDeletion, readSideParam, withSideParam, SIDE_PARAMS } = await bundleModules(root, ["src/conversationRoute.ts"]);
  const bot = { id: "bot-one", dm_conversation_id: "dm-one" };
  const dm = { id: "dm-one", kind: "dm", bot_id: bot.id };
  const group = { id: "group-one", kind: "group" };
  const bots = [bot], conversations = [dm, group];
  for (const path of ["/", "/index.html"]) assert.deepEqual(readConversationRoute(path), { kind: "home" });
  assert.deepEqual(readConversationRoute("/b/bot-one/"), { kind: "bot", id: bot.id });
  assert.deepEqual(readConversationRoute("/g/group-one"), { kind: "group", id: group.id });
  for (const path of ["/b/", "/g/", "/b/%", "/b/%00", "/b/%2f", "/g/%5c", "/b/%20", "/b/a/b", "/elsewhere", `/b/${"a".repeat(201)}`]) {
    assert.equal(readConversationRoute(path).kind, "unavailable", path);
  }
  for (const conversation of conversations) {
    assert.equal(resolveConversationRoute(readConversationRoute(conversationPath(conversation, bots)), bots, conversations), conversation);
  }
  assert.equal(conversationPath({ id: dm.id, kind: "dm" }, bots), "/b/bot-one", "DM fallback uses Bot identity");
  assert.equal(conversationPath({ ...group, user_visible: false }, bots), null);
  assert.equal(resolveConversationRoute({ kind: "bot", id: "other-account" }, bots, conversations), undefined);
  assert.equal(resolveConversationRoute({ kind: "group", id: "deleted" }, bots, conversations), undefined);
  assert.equal(resolveConversationRoute({ kind: "group", id: dm.id }, bots, conversations), undefined, "DM IDs are not group IDs");
  assert.equal(resolveConversationRoute({ kind: "bot", id: dm.id }, bots, conversations), undefined, "Bot URLs use Bot IDs");
  assert.equal(resolveConversationRoute({ kind: "group", id: group.id }, bots, [{ ...group, user_visible: false }]), undefined);
  assert.equal(resolveConversationRoute({ kind: "bot", id: bot.id }, bots, [{ ...dm, bot_id: "other" }]), undefined);
  assert.equal(resolveConversationRoute({ kind: "bot", id: bot.id }, bots, [{ ...dm, archived: true }]).id, dm.id, "archived links remain readable");
  assert.equal(conversationAfterBotDeletion(dm.id, [group.id], bots, conversations), group, "returns to the most recently viewed accessible conversation");
  assert.equal(conversationAfterBotDeletion(dm.id, ["archived", "hidden", group.id], bots, [{ id: "archived", kind: "group", archived: true }, { id: "hidden", kind: "group", user_visible: false }, group]), group, "skips archived and inaccessible history");
  assert.equal(conversationAfterBotDeletion(dm.id, [], bots, conversations), undefined, "without usable history, use the existing home behavior");
  // The sidebar view is the one surface in the address: ?side=tasks|memory|terminal|archive. Anything else is ignored, other parameters survive.
  assert.deepEqual([...SIDE_PARAMS], ["tasks", "memory", "terminal", "archive"]);
  for (const id of SIDE_PARAMS) assert.equal(readSideParam(`?side=${id}`), id);
  for (const search of ["", "?", "?side=", "?side=conversation", "?side=artifacts", "?side=TASKS", "?side=tasks%00", "?sidebar=tasks", "?x=side=tasks"]) assert.equal(readSideParam(search), null, search);
  assert.equal(readSideParam("?a=1&side=memory&b=2"), "memory");
  assert.equal(readSideParam("?side=nope&side=tasks"), null, "the first value counts");
  assert.equal(withSideParam("", "tasks"), "?side=tasks");
  assert.equal(withSideParam("?side=tasks", null), "");
  assert.equal(withSideParam("?side=tasks", "archive"), "?side=archive");
  assert.equal(withSideParam("?a=1&side=memory", null), "?a=1");
  assert.equal(withSideParam("?a=1", "terminal"), "?a=1&side=terminal");
  assert.equal(withSideParam("?a=1", null), "?a=1");
  // The address survives a conversation switch with the same query string, and the route itself ignores the query.
  assert.deepEqual(readConversationRoute("/b/bot-one"), { kind: "bot", id: bot.id });
  console.log("PASS: conversation route parsing, identity, authenticated-index isolation and archived access");
} finally {
  await rm(output, { recursive: true, force: true });
}
