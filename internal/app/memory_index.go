package app

import (
	"net/http"
	"strings"
)

// memoryEntry is one row of the workspace memory page: the memory plus what
// the page needs to say whose it is and where it came from, so the client
// makes no second request per row.
type memoryEntry struct {
	Memory
	BotName          string `json:"bot_name,omitempty"`
	ConversationName string `json:"conversation_name,omitempty"`
	ConversationKind string `json:"conversation_kind,omitempty"`
	// Origin is "user" (typed on the memory page), "bot_stated" (a Bot saved
	// something the person said) or "bot_inferred".
	Origin        string `json:"origin"`
	SourceExcerpt string `json:"source_excerpt,omitempty"`
	SourceAt      string `json:"source_at,omitempty"`
}

func memoryOriginKind(origin string) string {
	switch origin {
	case memoryOriginOwner:
		return "user"
	case memoryOriginUserTurn, memoryOriginUserOutsideTurn:
		return "bot_stated"
	}
	return "bot_inferred"
}

func (s *Server) memoryIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method", "method not allowed")
		return
	}
	all, err := s.store.AllMemories()
	if err != nil {
		writeErr(w, 500, "storage", err.Error())
		return
	}
	origins := s.store.memoryOrigins(all)
	botNames := map[string]string{}
	if bots, e := s.store.ListBots(); e == nil {
		for _, b := range bots {
			botNames[b.ID] = b.Name
		}
	}
	convs := map[string]Conversation{}
	out := make([]memoryEntry, 0, len(all))
	for _, m := range all {
		c, ok := convs[m.ConversationID]
		if !ok {
			c, _ = s.store.GetConversation(m.ConversationID)
			convs[m.ConversationID] = c
		}
		botID := m.BotID
		if botID == "" && c.Kind == "dm" {
			botID = c.BotID
		}
		e := memoryEntry{Memory: m, BotName: botNames[botID], ConversationKind: c.Kind, Origin: memoryOriginKind(origins[m.ID])}
		if m.Scope != memoryScopeBot || c.Kind == "group" {
			e.ConversationName = c.Name
		}
		if m.BotID == "" && botID != "" {
			e.Memory.BotID = botID
		}
		if m.SourceMessageID != "" {
			if msg, err := s.store.GetMessage(m.SourceMessageID); err == nil {
				e.SourceExcerpt = trimRunes(strings.TrimSpace(msg.Content), 160)
				e.SourceAt = msg.CreatedAt
			}
		}
		out = append(out, e)
	}
	writeJSON(w, 200, map[string]any{"memories": out})
}
