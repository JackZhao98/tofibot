import assert from "node:assert/strict";
import { openUiModules } from "./ui-modules.mjs";

const modules = await openUiModules();

try {
  const { foldCompletedProgress, latestProgressByRun, progressStatusText } = await modules.load("/src/runProgress.ts");
  const run = { id: "run", conversation_id: "c", bot_id: "bot", status: "done", created_at: "2026-10-01T00:00:00Z", updated_at: "2026-10-01T00:00:00Z" };
  const msg = (seq, kind, content) => ({ id: `m${seq}`, conversation_id: "c", seq, role: "assistant", ...(kind ? { kind } : {}), run_id: "run", content, created_at: "2026-10-01T00:00:00Z" });
  const ids = (list) => list.map(m => m.id);

  // Incident shape: an untagged answer mid-run (segment), a <progress> note (stored as kind progress), then an unrelated final message.
  const incident = [msg(1, "segment", "OK, changed to 2:30 daily."), msg(2, "progress", "checking the page"), msg(3, "", "Other work finished.")];
  const folded = foldCompletedProgress(incident, [run]);
  assert.deepEqual(ids(folded.visible), ["m1", "m3"], "untagged answer stays visible in order; <progress> note folds");
  assert.deepEqual(ids(folded.progressByFinalId.get("m3")), ["m2"]);

  const legacy = foldCompletedProgress([msg(1, "progress", "legacy"), msg(2, "", "final")], [run]);
  assert.deepEqual(ids(legacy.visible), ["m2"], "legacy progress rows keep folding");

  const mixed = foldCompletedProgress([msg(1, "progress", "a"), msg(2, "segment", "b"), msg(3, "progress", "c"), msg(4, "", "final")], [run]);
  assert.deepEqual(ids(mixed.visible), ["m2", "m4"], "only progress parts fold, in any position");
  assert.deepEqual(ids(mixed.progressByFinalId.get("m4")), ["m1", "m3"]);

  const running = foldCompletedProgress(incident, [{ ...run, status: "running" }]);
  assert.equal(running.visible.length, 3, "nothing folds while the run is not done");
  // Private working text of a structured run never renders in the chat: not while
  // the run works, not when it ends without a final answer, not in a failed run.
  const internalOnly = [msg(1, "segment", "My line."), msg(2, "internal", "Waiting on the other member."), msg(3, "progress", "a note")];
  for (const status of ["running", "done", "failed", "cancelled"]) {
    const result = foldCompletedProgress(internalOnly, [{ ...run, status }]);
    assert.ok(!ids(result.visible).includes("m2"), `internal text is not a chat row (${status})`);
  }
  assert.ok(ids(foldCompletedProgress(internalOnly, [{ ...run, status: "done" }]).visible).includes("m3"), "a say note keeps its own rule without a final");
  const withFinal = foldCompletedProgress([msg(1, "internal", "thinking aloud"), msg(2, "", "final")], [run]);
  assert.deepEqual(ids(withFinal.visible), ["m2"]);
  assert.deepEqual(ids(withFinal.progressByFinalId.get("m2")), ["m1"], "activity still reaches it");
  console.log("run progress checks: PASS (answer visible, <progress> folded, legacy folded, incident shape)");
assert.equal(progressStatusText("Checking RunActivity.tsx now. More detail follows."), "Checking RunActivity.tsx now.");
  assert.deepEqual(latestProgressByRun([msg(1, "progress", "Starting the audit."), msg(2, "progress", "Finishing the audit.")]).run.text, "Finishing the audit.");
} finally {
  await modules.close();
}
