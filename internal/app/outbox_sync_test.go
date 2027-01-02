package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func outboxFixture(t *testing.T) (*Server, string, Conversation, Run) {
	t.Helper()
	s, root, _ := newGuestInputServer(t)
	old := guestOutboxDir
	guestOutboxDir = filepath.Join(root, "home", "outbox")
	t.Cleanup(func() { guestOutboxDir = old })
	if err := os.MkdirAll(guestOutboxDir, 0o770); err != nil {
		t.Fatal(err)
	}
	bot, _ := s.store.CreateBot("synthetic", "", "model")
	conv, _ := s.store.GetConversation(bot.DMConversationID)
	_, run, _, err := s.store.AddUserRun(conv.ID, bot.ID, "make the report", "outbox-run")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.store.SetRunStatus(run.ID, "running", ""); err != nil || !ok {
		t.Fatalf("running=%v %v", ok, err)
	}
	return s, root, conv, run
}

func markComputerUse(t *testing.T, s *Server, conv Conversation, run Run) {
	t.Helper()
	if _, err := s.store.db.Exec(`INSERT INTO tool_activities(conversation_id,bot_id,run_id,call_id,name,status,started_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		conv.ID, run.BotID, run.ID, "call-1", "computer_shell", "completed", now(), now()); err != nil {
		t.Fatal(err)
	}
}

func TestOutboxSyncCopiesNewFilesOnceAndRefusesUnsafeOnes(t *testing.T) {
	s, root, conv, run := outboxFixture(t)
	out := guestOutboxDir
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(out, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o770); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o660); err != nil {
			t.Fatal(err)
		}
	}
	write("report.txt", "first")
	write("sub/report.txt", "second, same name")
	// Things that must not be copied: a link to a file outside the outbox, a
	// link to a folder, and a file over the per-file cap.
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("outside the outbox"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(out, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "home"), filepath.Join(out, "homelink")); err != nil {
		t.Fatal(err)
	}
	big, err := os.Create(filepath.Join(out, "huge.bin"))
	if err != nil {
		t.Fatal(err)
	}
	big.Truncate(outboxFileBytes + 1)
	big.Close()

	// A run that never used the computer does not touch it.
	if got := s.stageOutbox(context.Background(), run, conv); got != (outboxResult{}) {
		t.Fatalf("run without computer use synced: %+v", got)
	}
	markComputerUse(t, s, conv, run)
	got := s.stageOutbox(context.Background(), run, conv)
	if got.Staged != 2 || got.Refused != 1 {
		t.Fatalf("first sync: %+v", got)
	}
	names := s.store.runAttachmentNames(run.ID)
	if len(names) != 2 || names[0] == names[1] {
		t.Fatalf("names=%v", names)
	}
	var n int
	s.store.db.QueryRow(`SELECT COUNT(*) FROM attachments WHERE origin='outbox' AND bot_id=? AND sha256 IS NOT NULL`, run.BotID).Scan(&n)
	if n != 2 {
		t.Fatalf("outbox rows=%d", n)
	}
	// Nothing on the computer was removed or changed.
	for _, rel := range []string{"report.txt", "sub/report.txt", "leak.txt", "huge.bin"} {
		if _, err := os.Lstat(filepath.Join(out, rel)); err != nil {
			t.Fatalf("%s was touched: %v", rel, err)
		}
	}
	// No attachment holds the outside file's bytes.
	var all []string
	rows, _ := s.store.db.Query(`SELECT id FROM attachments`)
	for rows.Next() {
		var id string
		rows.Scan(&id)
		all = append(all, id)
	}
	rows.Close()
	for _, id := range all {
		if b, _ := os.ReadFile(filepath.Join(s.store.mustAttachmentRoot(t), id+".upload")); strings.Contains(string(b), "outside the outbox") {
			t.Fatal("a link target was exported")
		}
	}

	// Second sync: same files, nothing new.
	again := s.stageOutbox(context.Background(), run, conv)
	if again.Staged != 0 || again.Skipped != 2 {
		t.Fatalf("repeat sync: %+v", again)
	}
	// A changed file is copied again; a merely touched one is not.
	write("report.txt", "first, edited")
	if got = s.stageOutbox(context.Background(), run, conv); got.Staged != 1 {
		t.Fatalf("edited file: %+v", got)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(out, "sub", "report.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if got = s.stageOutbox(context.Background(), run, conv); got.Staged != 0 {
		t.Fatalf("touched file copied again: %+v", got)
	}

	// The run is cancelled and its staged copies are discarded: the ledger must
	// not claim they exist, so the files come back with the next reply.
	s.store.cleanupRunAttachments(run.ID)
	s.store.SetRunStatus(run.ID, "done", "")
	_, run2, _, err := s.store.AddUserRun(conv.ID, run.BotID, "again", "outbox-run-2")
	if err != nil {
		t.Fatal(err)
	}
	s.store.SetRunStatus(run2.ID, "running", "")
	markComputerUse(t, s, conv, Run{ID: run2.ID, BotID: run.BotID})
	if got = s.stageOutbox(context.Background(), run2, conv); got.Staged != 2 {
		t.Fatalf("after discard: %+v", got)
	}
}

func TestOutboxSyncKeepsWithinTheReplyCap(t *testing.T) {
	s, _, conv, run := outboxFixture(t)
	for i := 0; i < 10; i++ {
		if err := os.WriteFile(filepath.Join(guestOutboxDir, "f"+string(rune('a'+i))+".txt"), []byte{byte('a' + i)}, 0o660); err != nil {
			t.Fatal(err)
		}
	}
	markComputerUse(t, s, conv, run)
	got := s.stageOutbox(context.Background(), run, conv)
	if got.Staged != outboxRunFileCap || got.Deferred != 2 {
		t.Fatalf("%+v", got)
	}
	// The two that did not fit are still in the outbox and not in the ledger.
	var n int
	s.store.db.QueryRow(`SELECT COUNT(*) FROM outbox_synced`).Scan(&n)
	if n != outboxRunFileCap {
		t.Fatalf("ledger=%d", n)
	}
}

func TestGuestExportRefusesSymlinksWhenAsked(t *testing.T) {
	s, root, _, run := outboxFixture(t)
	if err := os.WriteFile(filepath.Join(root, "outside.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../outside.txt", filepath.Join(guestOutboxDir, "l.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(guestOutboxDir, "ok.txt"), []byte("ok"), 0o660); err != nil {
		t.Fatal(err)
	}
	args := func(p string, noLinks bool) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"path": p, "offset": 0, "limit": 1024, "no_symlinks": noLinks})
		return b
	}
	if _, err := s.microVMAction(context.Background(), run, "files.export_chunk", args(filepath.Join(guestOutboxDir, "l.txt"), true)); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("link was exported: %v", err)
	}
	if _, err := s.microVMAction(context.Background(), run, "files.export_chunk", args(filepath.Join(guestOutboxDir, "ok.txt"), true)); err != nil {
		t.Fatalf("regular file refused: %v", err)
	}
	// publish_file keeps its old behaviour (links inside /workspace still work).
	if _, err := s.microVMAction(context.Background(), run, "files.export_chunk", args(filepath.Join(guestOutboxDir, "l.txt"), false)); err != nil {
		t.Fatalf("publish path changed: %v", err)
	}
}

// A full account stops the outbox sync with one deferral; the files stay on the
// computer, and a publish_file import returns the stable code.
func TestQuotaStopsOutboxSyncAndPublish(t *testing.T) {
	s, _, conv, run := outboxFixture(t)
	s.store.storage.minFree = -1
	zero := int64(0)
	s.store.storage.limit = func() *int64 { return &zero }
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(guestOutboxDir, name), []byte("data "+name), 0o660); err != nil {
			t.Fatal(err)
		}
	}
	markComputerUse(t, s, conv, run)
	got := s.stageOutbox(context.Background(), run, conv)
	if got.Staged != 0 || got.Deferred != 1 || got.Refused != 0 {
		t.Fatalf("full account sync: %+v", got)
	}
	_, _, err := s.importGuestFile(context.Background(), run, conv, guestFileImport{Path: filepath.Join(guestOutboxDir, "a.txt"), Opts: attachmentOpts{Origin: attachmentOriginPublished, BotID: run.BotID}})
	if storageErrorCode(err) != StorageQuotaExceededCode {
		t.Fatalf("publish on a full account: %v", err)
	}
	// Room again: the same files go through.
	s.store.storage.limit = nil
	if got = s.stageOutbox(context.Background(), run, conv); got.Staged != 2 {
		t.Fatalf("after raising the limit: %+v", got)
	}
}

// A file the Bot saved in the outbox and also published itself, under another
// name, rides with the reply once, and no later reply sends it again.
func TestOutboxSkipsContentTheRunAlreadyPublished(t *testing.T) {
	s, _, conv, run := outboxFixture(t)
	markComputerUse(t, s, conv, run)
	p := filepath.Join(guestOutboxDir, "clip.mp4")
	if err := os.WriteFile(p, []byte("synthetic video bytes"), 0o660); err != nil {
		t.Fatal(err)
	}
	publish := s.publishAttachmentTools(conv, run)[0]
	raw, _ := json.Marshal(map[string]string{"path": p, "name": "renamed clip.mp4"})
	if _, err := publish.Execute(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	got := s.stageOutbox(context.Background(), run, conv)
	if got.Staged != 0 || got.Skipped+got.Handled != 1 {
		t.Fatalf("sync after publish: %+v", got)
	}
	if names := s.store.runAttachmentNames(run.ID); len(names) != 1 || names[0] != "renamed clip.mp4" {
		t.Fatalf("reply files = %v", names)
	}
	var outbox int
	s.store.db.QueryRow(`SELECT COUNT(*) FROM attachments WHERE origin='outbox'`).Scan(&outbox)
	if outbox != 0 {
		t.Fatalf("an outbox copy was kept: %d", outbox)
	}
	if !s.store.outboxAlreadySynced(p, int64(len("synthetic video bytes")), mtimeNS(t, p)) {
		t.Fatal("the ledger does not hold the published file, so a later reply would send it again")
	}
}

func mtimeNS(t *testing.T, p string) int64 {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime().UnixNano()
}

// A run whose Bot names its files sends only those: its other new outbox files
// are recorded as handled, and no later reply sends them (test machine,
// 2026-11-16: two pictures named, seven delivered).
func TestOutboxSendsOnlyTheNamedFilesWhenTheRunNamesSome(t *testing.T) {
	s, root, conv, run := outboxFixture(t)
	old := messageAttachmentRoot
	messageAttachmentRoot = root
	t.Cleanup(func() { messageAttachmentRoot = old })
	markComputerUse(t, s, conv, run)
	dir := filepath.Join(guestOutboxDir, "candidates")
	if err := os.MkdirAll(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.jpg", "b.jpg", "c.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("synthetic picture "+n), 0o660); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := messageCall(s, conv, run, "named-1", `{"purpose":"answer","outcome":"done","text":"One picture.","attachments":[{"path":`+jsonQuote(filepath.Join(dir, "a.jpg"))+`}]}`); err != nil {
		t.Fatal(err)
	}
	if got := s.stageOutbox(context.Background(), run, conv); got.Staged != 0 {
		t.Fatalf("outbox in a run that named its files: %+v", got)
	}
	if names := s.store.runAttachmentNames(run.ID); len(names) != 1 || names[0] != "a.jpg" {
		t.Fatalf("reply files %v, want only the named picture", names)
	}

	if ok, err := s.store.SetRunStatus(run.ID, "done", ""); err != nil || !ok {
		t.Fatalf("done=%v %v", ok, err)
	}
	_, later, _, err := s.store.AddUserRun(conv.ID, run.BotID, "anything else?", "outbox-run-later")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.store.SetRunStatus(later.ID, "running", ""); err != nil || !ok {
		t.Fatalf("running=%v %v", ok, err)
	}
	markComputerUse(t, s, conv, later)
	if got := s.stageOutbox(context.Background(), later, conv); got.Staged != 0 {
		t.Fatalf("a later reply sent the files the first run did not name: %+v", got)
	}
}

// Outbox files from before a run that names its files wait for a run that
// names none.
func TestOutboxBacklogWaitsForARunThatNamesNoFiles(t *testing.T) {
	s, root, conv, run := outboxFixture(t)
	old := messageAttachmentRoot
	messageAttachmentRoot = root
	t.Cleanup(func() { messageAttachmentRoot = old })
	markComputerUse(t, s, conv, run)
	backlog := filepath.Join(guestOutboxDir, "report.pdf")
	if err := os.WriteFile(backlog, []byte("synthetic report"), 0o660); err != nil {
		t.Fatal(err)
	}
	earlier := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(backlog, earlier, earlier); err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(root, "named.png")
	if err := os.WriteFile(named, []byte("synthetic named"), 0o660); err != nil {
		t.Fatal(err)
	}
	if _, err := messageCall(s, conv, run, "named-2", `{"purpose":"answer","outcome":"done","text":"Here.","attachments":[{"path":`+jsonQuote(named)+`}]}`); err != nil {
		t.Fatal(err)
	}
	if got := s.stageOutbox(context.Background(), run, conv); got.Staged != 0 || got.Deferred != 1 || got.Handled != 0 {
		t.Fatalf("backlog in a run that named its files: %+v", got)
	}

	if ok, err := s.store.SetRunStatus(run.ID, "done", ""); err != nil || !ok {
		t.Fatalf("done=%v %v", ok, err)
	}
	_, next, _, err := s.store.AddUserRun(conv.ID, run.BotID, "and the report?", "outbox-run-next")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.store.SetRunStatus(next.ID, "running", ""); err != nil || !ok {
		t.Fatalf("running=%v %v", ok, err)
	}
	markComputerUse(t, s, conv, next)
	if got := s.stageOutbox(context.Background(), next, conv); got.Staged != 1 {
		t.Fatalf("the waiting file did not go with a run that names none: %+v", got)
	}
}
