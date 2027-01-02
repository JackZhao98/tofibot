import assert from "node:assert/strict";
import { openUiModules } from "./ui-modules.mjs";

const modules = await openUiModules();
try {
  const { batchDecisions, remainingAfterBatch, recapHasNews } = await modules.load("/src/approvalQueue.ts");
  const card = (id) => ({ question_id: id });
  const pending = [card("a"), card("b"), card("c")];

  // Decisions keep queue order and only carry selected cards.
  assert.deepEqual(batchDecisions(pending, new Set(["c", "a"]), true), [
    { question_id: "a", value: true },
    { question_id: "c", value: true },
  ]);
  assert.deepEqual(batchDecisions(pending, new Set(), false), []);

  // Decided cards drop out; a stale card that failed stays in the queue.
  assert.deepEqual(
    remainingAfterBatch(pending, [
      { question_id: "a", ok: true },
      { question_id: "b", ok: false, error: "not_found" },
    ]).map((q) => q.question_id),
    ["b", "c"],
  );

  assert.equal(recapHasNews(undefined), false);
  assert.equal(recapHasNews({ expired: [], approved: 0, denied: 0 }), false);
  assert.equal(recapHasNews({ expired: [card("x")], approved: 0, denied: 0 }), true);
  assert.equal(recapHasNews({ expired: [], approved: 2, denied: 0 }), true);

  console.log("approval queue tests passed");
} finally {
  await modules.close();
}
