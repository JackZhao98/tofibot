package app

import (
	"strings"
	"testing"
)

// heldTask delegates one task from alpha to bravo and starts bravo's run.
func heldTask(t *testing.T, f taskFix) WorkItem {
	t.Helper()
	root := f.running(f.g.ID, f.a)
	_, child, err := f.s.AddHandoff(f.g.ID, f.a.ID, f.b.ID, root.ID, "Research the topic and write the report")
	if err != nil {
		t.Fatal(err)
	}
	f.start(child.ID)
	return f.taskOf(child.ID)
}

func TestChecklistVerifyAttachmentGatesDone(t *testing.T) {
	f := newTaskFix(t)
	task := heldTask(t, f)
	out, err := f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Reason: "plan", AddSteps: []ChecklistStep{
		{Text: "Write the report file", VerifyKind: verifyAttachmentExists, VerifyTarget: "att-report"},
		{Text: "Summarize findings"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Checklist) != 2 || out.Checklist[0].VerifyKind != verifyAttachmentExists {
		t.Fatalf("checklist %+v", out.Checklist)
	}
	step := out.Checklist[0].ID
	// Marking the step active checkpoints where work stands; it stays open.
	out, err = f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Items: []ChecklistChange{{ID: step, Status: checklistActive}}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Checklist[0].Status != checklistOpen || out.Checklist[0].StartedAt == "" {
		t.Fatalf("active step %+v", out.Checklist[0])
	}
	// The model claims done, but the declared evidence does not exist: the
	// host check fails, the step stays open and the failure is recorded.
	_, err = f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Items: []ChecklistChange{
		{ID: step, Status: checklistDone, Reason: "report written", Evidence: "att-report"},
	}})
	if codeOf(err) != "checklist_verify_failed" {
		t.Fatalf("done without evidence: %v", err)
	}
	got, err := f.s.GetWorkItem(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	item := got.Checklist[0]
	if item.Status != checklistOpen || item.VerifyStatus != verifyFailed || item.VerifyDetail == "" || item.VerifyAt == "" {
		t.Fatalf("failed step %+v", item)
	}
	// The giver cannot accept the task while a host check stands failed.
	if _, err = f.s.updateTask(f.a.ID, TaskUpdate{TaskID: task.ID, Status: "done"}); codeOf(err) != "checklist_verify_failed" {
		t.Fatalf("giver accept over failed check: %v", err)
	}
	// Once the artifact exists, the same claim passes and records evidence.
	if _, err = f.s.db.Exec(`INSERT INTO attachments(id,conversation_id,name,mime,size,disk_name,created_at) VALUES('att-report',?,'report.md','text/markdown',42,'att-report.md',?)`, f.g.ID, now()); err != nil {
		t.Fatal(err)
	}
	out, err = f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Items: []ChecklistChange{
		{ID: step, Status: checklistDone, Reason: "report written", Evidence: "att-report"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	item = out.Checklist[0]
	if item.Status != checklistDone || item.VerifyStatus != verifyPassed || item.Evidence != "att-report" || item.VerifyAt == "" {
		t.Fatalf("passed step %+v", item)
	}
}

func TestChecklistVerifyCannotBeWeakenedAtDone(t *testing.T) {
	f := newTaskFix(t)
	task := heldTask(t, f)
	out, err := f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Reason: "plan", AddSteps: []ChecklistStep{
		{Text: "Wait for the sub-task", VerifyKind: verifyTaskDone, VerifyTarget: "no-such-task"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	step := out.Checklist[0].ID
	// Swapping the declared criterion for an easier one at completion time
	// is refused; the declared check is the one that runs.
	_, err = f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Items: []ChecklistChange{
		{ID: step, Status: checklistDone, Reason: "done", Evidence: "trust me", VerifyKind: verifyOutputNonempty},
	}})
	if codeOf(err) != "checklist_verify_locked" {
		t.Fatalf("weakened criterion: %v", err)
	}
	got, _ := f.s.GetWorkItem(task.ID)
	if got.Checklist[0].Status != checklistOpen {
		t.Fatalf("step closed on a swapped criterion %+v", got.Checklist[0])
	}
}

func TestChecklistOutputNonemptyRecapAndResume(t *testing.T) {
	f := newTaskFix(t)
	task := heldTask(t, f)
	out, err := f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Reason: "plan", AddSteps: []ChecklistStep{
		{Text: "Collect sources", VerifyKind: verifyOutputNonempty},
		{Text: "Draft the answer"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	step := out.Checklist[0].ID
	if _, err = f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Items: []ChecklistChange{
		{ID: step, Status: checklistDone, Reason: "collected"},
	}}); codeOf(err) != "checklist_verify_failed" {
		t.Fatalf("empty output accepted: %v", err)
	}
	out, err = f.s.updateTask(f.b.ID, TaskUpdate{TaskID: task.ID, Items: []ChecklistChange{
		{ID: step, Status: checklistDone, Reason: "collected", Evidence: "3 sources: a, b, c"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	recap := checklistRecap(out.Checklist)
	if !strings.Contains(recap, "1/2 done") || !strings.Contains(recap, "Draft the answer") {
		t.Fatalf("recap %q", recap)
	}
	// The resume record carries the checkpoint, so an interrupted run sees
	// which steps are done and which one is next.
	if _, err = f.s.db.Exec(`UPDATE work_items SET resume_state='{"goal":"research"}' WHERE id=?`, task.ID); err != nil {
		t.Fatal(err)
	}
	record := f.s.taskRecordText(task.ID)
	if !strings.Contains(record, "1/2 done") || !strings.Contains(record, "Draft the answer") {
		t.Fatalf("resume record missing checklist checkpoint:\n%s", record)
	}
}
