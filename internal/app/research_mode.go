package app

// Deep research (contracts/deep-research.md): a person can send a message in research mode. The run then plans first,
// asks the person to approve or adjust the plan, researches widely, and delivers a cited report. It reuses what
// exists: the web-research Skill, ask_user_question, the plan, and document artifacts. Only the mode is new.

import (
	"database/sql"
	"strings"
)

const messageModeResearch = "research"

// researchModeGuidance is model-facing, so English. No examples, by rule.
const researchModeGuidance = "\nThe person sent this request in deep research mode. Read the web-research Skill with read_skill first. Then, before researching, post a research plan with ask_user_question: the questions you will answer, the kinds of sources you will check, and what the report will contain; offer Start and allow_other so the person can adjust it, and wait. After the answer, follow the plan as adjusted: search widely, open and read the sources themselves (search results are only leads), prefer primary and recent sources, and keep track of where each fact came from. Deliver the report as a document artifact with a short summary first, sections that answer each question, a citation with link for every sourced claim, and a list of open questions or conflicting evidence. Then post a few lines in chat with the main findings and the link to the report.\n"

func migrateMessageModes(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS message_modes(message_id TEXT PRIMARY KEY,mode TEXT NOT NULL,
 FOREIGN KEY(message_id) REFERENCES messages(id) ON DELETE CASCADE)`)
	return err
}

func validMessageMode(mode string) bool { return mode == "" || mode == messageModeResearch }

func (s *Store) setMessageMode(messageID, mode string) error {
	if mode == "" || messageID == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT OR IGNORE INTO message_modes(message_id,mode) VALUES(?,?)`, messageID, mode)
	return err
}

func (s *Store) messageMode(messageID string) string {
	var mode string
	if messageID != "" {
		_ = s.db.QueryRow(`SELECT mode FROM message_modes WHERE message_id=?`, messageID).Scan(&mode)
	}
	return mode
}

// researchPrefix reads a leading "/research" command; the rest is the request. A bare command is not a request.
func researchPrefix(content string) (string, bool) {
	trimmed := strings.TrimLeft(content, " \t")
	if len(trimmed) < 10 || !strings.EqualFold(trimmed[:9], "/research") || (trimmed[9] != ' ' && trimmed[9] != '\n' && trimmed[9] != '\t') {
		return content, false
	}
	rest := strings.TrimSpace(trimmed[10:])
	return rest, rest != ""
}
