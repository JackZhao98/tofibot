package app

// Projects group group conversations under shared instructions and shared files.
// A project's files are ordinary attachment rows on a hidden holder conversation
// (attachments need a conversation), so quota, storage, download and retention
// machinery work unchanged. DMs never join a project: a Bot's DM is its lifelong
// thread, and project instructions would apply to all of it after the fact.

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

const (
	maxProjectInstructionsRunes = 8000
	maxProjectNameRunes         = 80
	maxProjectFilesListed       = 50
)

var (
	ErrProjectNotFound = errors.New("project not found")
	// ErrProjectHolder refuses deleting a project's files holder through the generic paths; delete the project instead.
	ErrProjectHolder = errors.New("this conversation holds a project's files; delete the project instead")
)

type Project struct {
	ID                  string       `json:"id"`
	Name                string       `json:"name"`
	Instructions        string       `json:"instructions"`
	FilesConversationID string       `json:"files_conversation_id"`
	CreatedAt           string       `json:"created_at"`
	UpdatedAt           string       `json:"updated_at"`
	ConversationIDs     []string     `json:"conversation_ids"`
	Files               []Attachment `json:"files,omitempty"`
}

func migrateProjects(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS projects(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 instructions TEXT NOT NULL DEFAULT '',
 files_conversation_id TEXT NOT NULL,
 sort_order INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL)`); err != nil {
		return err
	}
	if err := ensureColumn(db, "conversations", "project_id", `ALTER TABLE conversations ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS conversations_project ON conversations(project_id) WHERE project_id<>''`)
	return err
}

func cleanProjectName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Untitled project"
	}
	return trimRunes(name, maxProjectNameRunes)
}

func (s *Store) CreateProject(name string) (Project, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	id, holder, t := uuid.NewString(), uuid.NewString(), now()
	if _, err = tx.Exec(`INSERT INTO conversations(id,kind,name,updated_at,user_visible) VALUES(?,?,?,?,0)`, holder, "group", "project files", t); err != nil {
		return Project{}, err
	}
	if _, err = tx.Exec(`INSERT INTO projects(id,name,files_conversation_id,created_at,updated_at) VALUES(?,?,?,?,?)`, id, cleanProjectName(name), holder, t, t); err != nil {
		return Project{}, err
	}
	if err = insertWorkspaceEventTx(tx, workspaceScopeGroups, t); err != nil {
		return Project{}, err
	}
	if err = tx.Commit(); err != nil {
		return Project{}, err
	}
	return s.GetProject(id)
}

func (s *Store) ListProjects() ([]Project, error) {
	rows, err := s.db.Query(`SELECT id,name,instructions,files_conversation_id,created_at,updated_at FROM projects ORDER BY sort_order,created_at,id`)
	if err != nil {
		return nil, err
	}
	out := []Project{}
	byID := map[string]int{}
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Name, &p.Instructions, &p.FilesConversationID, &p.CreatedAt, &p.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		p.ConversationIDs = []string{}
		byID[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	convs, err := s.db.Query(`SELECT id,project_id FROM conversations WHERE project_id<>'' AND user_visible=1 ORDER BY updated_at DESC,id`)
	if err != nil {
		return nil, err
	}
	defer convs.Close()
	for convs.Next() {
		var id, project string
		if err := convs.Scan(&id, &project); err != nil {
			return nil, err
		}
		if i, ok := byID[project]; ok {
			out[i].ConversationIDs = append(out[i].ConversationIDs, id)
		}
	}
	return out, convs.Err()
}

func (s *Store) GetProject(id string) (Project, error) {
	var p Project
	err := s.db.QueryRow(`SELECT id,name,instructions,files_conversation_id,created_at,updated_at FROM projects WHERE id=?`, id).Scan(&p.ID, &p.Name, &p.Instructions, &p.FilesConversationID, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrProjectNotFound
	}
	if err != nil {
		return Project{}, err
	}
	p.ConversationIDs = []string{}
	rows, err := s.db.Query(`SELECT id FROM conversations WHERE project_id=? AND user_visible=1 ORDER BY updated_at DESC,id`, id)
	if err != nil {
		return Project{}, err
	}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return Project{}, err
		}
		p.ConversationIDs = append(p.ConversationIDs, c)
	}
	rows.Close()
	p.Files, err = s.projectFiles(p.FilesConversationID)
	return p, err
}

func (s *Store) projectFiles(holder string) ([]Attachment, error) {
	rows, err := s.db.Query(`SELECT id,conversation_id,name,mime,size,created_at FROM attachments WHERE conversation_id=? AND expired_at IS NULL ORDER BY created_at,id`, holder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.ConversationID, &a.Name, &a.MIME, &a.Size, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) UpdateProject(id string, name, instructions *string) (Project, error) {
	if _, err := s.GetProject(id); err != nil {
		return Project{}, err
	}
	t := now()
	if name != nil {
		if _, err := s.db.Exec(`UPDATE projects SET name=?,updated_at=? WHERE id=?`, cleanProjectName(*name), t, id); err != nil {
			return Project{}, err
		}
	}
	if instructions != nil {
		if _, err := s.db.Exec(`UPDATE projects SET instructions=?,updated_at=? WHERE id=?`, trimRunes(strings.TrimSpace(*instructions), maxProjectInstructionsRunes), t, id); err != nil {
			return Project{}, err
		}
	}
	_ = s.touchWorkspace()
	return s.GetProject(id)
}

func (s *Store) touchWorkspace() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertWorkspaceEventTx(tx, workspaceScopeGroups, now()); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteProject detaches the project's chats (they survive) and returns the
// holder conversation id, which the caller deletes through the normal path.
func (s *Store) DeleteProject(id string) (string, error) {
	p, err := s.GetProject(id)
	if err != nil {
		return "", err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE conversations SET project_id='' WHERE project_id=?`, id); err != nil {
		return "", err
	}
	if _, err = tx.Exec(`DELETE FROM projects WHERE id=?`, id); err != nil {
		return "", err
	}
	if err = insertWorkspaceEventTx(tx, workspaceScopeGroups, now()); err != nil {
		return "", err
	}
	return p.FilesConversationID, tx.Commit()
}

func (s *Store) SetConversationProject(conv, project string) (Conversation, error) {
	if _, err := s.GetConversation(conv); err != nil {
		return Conversation{}, err
	}
	if project != "" {
		if _, err := s.GetProject(project); err != nil {
			return Conversation{}, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Conversation{}, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE conversations SET project_id=? WHERE id=?`, project, conv); err != nil {
		return Conversation{}, err
	}
	if err = insertWorkspaceEventTx(tx, workspaceScopeGroups, now()); err != nil {
		return Conversation{}, err
	}
	if err = tx.Commit(); err != nil {
		return Conversation{}, err
	}
	return s.GetConversation(conv)
}

func (s *Store) isProjectHolder(conv string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE files_conversation_id=?`, conv).Scan(&n)
	return n > 0
}

// removeProjectFile deletes a project file; one a message already carries becomes a tombstone (the message keeps its card).
func (s *Store) removeProjectFile(id string) error {
	var bound int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM attachment_messages WHERE attachment_id=?`, id).Scan(&bound); err != nil {
		return err
	}
	if bound > 0 {
		return s.expireAttachment(id)
	}
	return s.deleteUnboundAttachment(id)
}

// conversationProject is the project whose instructions and files a conversation uses; ok is false when none.
// A Bot's direct chat may sit in a folder for order only: it is the Bot's lifelong thread, so it never takes a folder's instructions or files.
func (s *Store) conversationProject(conv string) (Project, bool) {
	var id string
	if err := s.db.QueryRow(`SELECT project_id FROM conversations WHERE id=? AND kind='group'`, conv).Scan(&id); err != nil || id == "" {
		return Project{}, false
	}
	var p Project
	if err := s.db.QueryRow(`SELECT id,name,instructions,files_conversation_id FROM projects WHERE id=?`, id).Scan(&p.ID, &p.Name, &p.Instructions, &p.FilesConversationID); err != nil {
		return Project{}, false
	}
	return p, true
}

// withProjectInstructions adds a project chat's shared instructions after the Bot's own.
func (s *Store) withProjectInstructions(conv, bot string) string {
	p, ok := s.conversationProject(conv)
	if !ok || p.Instructions == "" {
		return bot
	}
	block := "Project \"" + p.Name + "\" instructions (shared by every chat in this project):\n" + p.Instructions
	if strings.TrimSpace(bot) == "" {
		return block
	}
	return bot + "\n\n" + block
}

// projectFilesContext lists a project chat's shared files for read_attachment.
func (s *Store) projectFilesContext(conv string) string {
	p, ok := s.conversationProject(conv)
	if !ok {
		return ""
	}
	files, err := s.projectFiles(p.FilesConversationID)
	if err != nil || len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[project files]\nShared files of project \"" + p.Name + "\". Open one with read_attachment.\n")
	for i, f := range files {
		if i == maxProjectFilesListed {
			fmt.Fprintf(&b, "(%d more not listed)\n", len(files)-i)
			break
		}
		fmt.Fprintf(&b, "- attachment_id=%s name=%q size=%d\n", f.ID, f.Name, f.Size)
	}
	b.WriteString("[/project files]")
	return b.String()
}

func (s *Server) routeProjects(w http.ResponseWriter, r *http.Request, p string) bool {
	if p != "projects" && !strings.HasPrefix(p, "projects/") {
		return false
	}
	rest := strings.Trim(strings.TrimPrefix(p, "projects"), "/")
	parts := strings.Split(rest, "/")
	if rest == "" {
		switch r.Method {
		case http.MethodGet:
			v, err := s.store.ListProjects()
			if err != nil {
				writeErr(w, 500, "internal", "projects unavailable")
				return true
			}
			writeJSON(w, 200, map[string]any{"projects": v})
		case http.MethodPost:
			var in struct {
				Name string `json:"name"`
			}
			if decode(r, &in) != nil {
				writeErr(w, 400, "invalid_request", "invalid request")
				return true
			}
			v, err := s.store.CreateProject(in.Name)
			if err != nil {
				writeErr(w, 500, "internal", "project not created")
				return true
			}
			writeJSON(w, 201, v)
		default:
			writeErr(w, 405, "method", "method not allowed")
		}
		return true
	}
	id := parts[0]
	if len(parts) == 3 && parts[1] == "files" && r.Method == http.MethodDelete {
		proj, err := s.store.GetProject(id)
		if err != nil {
			writeErr(w, 404, "not_found", "project not found")
			return true
		}
		var owner string
		if s.store.db.QueryRow(`SELECT conversation_id FROM attachments WHERE id=?`, parts[2]).Scan(&owner) != nil || owner != proj.FilesConversationID {
			writeErr(w, 404, "not_found", "file not found")
			return true
		}
		if err := s.store.removeProjectFile(parts[2]); err != nil {
			writeErr(w, 500, "internal", "file not deleted")
			return true
		}
		v, _ := s.store.GetProject(id)
		writeJSON(w, 200, v)
		return true
	}
	if len(parts) != 1 {
		writeErr(w, 404, "not_found", "not found")
		return true
	}
	switch r.Method {
	case http.MethodGet:
		v, err := s.store.GetProject(id)
		if err != nil {
			writeErr(w, 404, "not_found", "project not found")
			return true
		}
		writeJSON(w, 200, v)
	case http.MethodPatch:
		var in struct {
			Name         *string `json:"name"`
			Instructions *string `json:"instructions"`
		}
		if decode(r, &in) != nil {
			writeErr(w, 400, "invalid_request", "invalid request")
			return true
		}
		v, err := s.store.UpdateProject(id, in.Name, in.Instructions)
		if errors.Is(err, ErrProjectNotFound) {
			writeErr(w, 404, "not_found", "project not found")
			return true
		}
		if err != nil {
			writeErr(w, 500, "internal", "project not saved")
			return true
		}
		writeJSON(w, 200, v)
	case http.MethodDelete:
		holder, err := s.store.DeleteProject(id)
		if errors.Is(err, ErrProjectNotFound) {
			writeErr(w, 404, "not_found", "project not found")
			return true
		}
		if err != nil {
			writeErr(w, 500, "internal", "project not deleted")
			return true
		}
		if _, err := s.store.DeleteGroup(holder); err != nil {
			log.Printf("projects: files holder %s not removed: %v", holder, err)
			writeErr(w, 500, "project_files_not_deleted", "the project was deleted but its files were not")
			return true
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeErr(w, 405, "method", "method not allowed")
	}
	return true
}
