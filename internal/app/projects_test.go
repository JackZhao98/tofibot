package app

import (
	"errors"
	"strings"
	"testing"
)

func TestProjects(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := migrateProjects(s.db); err != nil {
		t.Fatal("migration is idempotent:", err)
	}
	bot, err := s.CreateBot("bot", "Be brief.", "model")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject("  Launch  ")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Launch" || p.FilesConversationID == "" {
		t.Fatalf("project = %+v", p)
	}
	list, err := s.ListConversations(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.ID == p.FilesConversationID {
			t.Fatal("the files holder is hidden from the conversation list")
		}
	}

	// A DM may sit in a folder for order; the checks below prove it still gets no folder instructions or files.
	if dm, err := s.SetConversationProject(bot.DMConversationID, p.ID); err != nil || dm.ProjectID != p.ID {
		t.Fatalf("a DM joins a folder: %+v %v", dm, err)
	}
	if _, err := s.CreateGroup("solo", []string{bot.ID}); err == nil {
		t.Fatal("outside a project a group still needs two Bots")
	}
	chat, err := s.CreateGroupIn("plan", []string{bot.ID}, p.ID)
	if err != nil {
		t.Fatal("a project chat may have one Bot:", err)
	}
	if chat.ProjectID != p.ID {
		t.Fatalf("project_id = %q", chat.ProjectID)
	}

	instr := "Use metric units."
	if _, err := s.UpdateProject(p.ID, nil, &instr); err != nil {
		t.Fatal(err)
	}
	got := s.withProjectInstructions(chat.ID, "Be brief.")
	if !strings.HasPrefix(got, "Be brief.") || !strings.Contains(got, "Use metric units.") {
		t.Fatalf("instructions = %q", got)
	}
	if s.withProjectInstructions(bot.DMConversationID, "Be brief.") != "Be brief." {
		t.Fatal("a chat outside the project gets no project instructions")
	}

	file, err := s.AddAttachment(p.FilesConversationID, "spec.txt", "text/plain", strings.NewReader("spec"))
	if err != nil {
		t.Fatal(err)
	}
	if ctx := s.projectFilesContext(chat.ID); !strings.Contains(ctx, file.ID) || !strings.Contains(ctx, "spec.txt") {
		t.Fatalf("files context = %q", ctx)
	}
	if s.projectFilesContext(bot.DMConversationID) != "" {
		t.Fatal("no file list outside the project")
	}
	if ok, err := s.attachmentAvailableInConversation(file.ID, chat.ID); err != nil || !ok {
		t.Fatalf("project chat can read the project file: %v %v", ok, err)
	}
	if ok, _ := s.attachmentAvailableInConversation(file.ID, bot.DMConversationID); ok {
		t.Fatal("a chat outside the project cannot read the project file")
	}

	full, err := s.GetProject(p.ID)
	if err != nil || len(full.Files) != 1 || len(full.ConversationIDs) != 2 {
		t.Fatalf("project = %+v err=%v", full, err)
	}

	if _, err := s.DeleteGroup(p.FilesConversationID); !errors.Is(err, ErrProjectHolder) {
		t.Fatalf("the holder cannot be deleted while its project exists, got %v", err)
	}
	if !s.isProjectHolder(p.FilesConversationID) || s.isProjectHolder(chat.ID) {
		t.Fatal("isProjectHolder")
	}
	if err := s.removeProjectFile(file.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := s.projectFiles(p.FilesConversationID); len(left) != 0 {
		t.Fatalf("removed file still listed: %+v", left)
	}
	holder, err := s.DeleteProject(p.ID)
	if err != nil || holder != p.FilesConversationID {
		t.Fatalf("delete: %q %v", holder, err)
	}
	if _, err := s.DeleteGroup(holder); err != nil {
		t.Fatal("holder deletes through the group path:", err)
	}
	after, err := s.GetConversation(chat.ID)
	if err != nil || after.ProjectID != "" {
		t.Fatalf("the chat survives, detached: %+v %v", after, err)
	}
	if _, err := s.GetProject(p.ID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatal("project is gone")
	}
}
