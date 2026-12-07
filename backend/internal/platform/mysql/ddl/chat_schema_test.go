package ddl_test

import (
	"regexp"
	"strings"
	"testing"

	"myblogx/internal/platform/mysql/ddl"
)

var chatTableBlockRe = regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+` + "`?" + `(chat_[a-z0-9_]+)` + "`?" + `\s*\((.*?)\)\s*ENGINE=`)

// TestChatSessionHasNoBogusSessionIDForeignKey verifies BUG-119 (de2a30ae):
// chat_session_models must not carry the bogus FOREIGN KEY referencing
// non-unique chat_msg_models(session_id) (which caused MySQL Error 1452).
func TestChatSessionHasNoBogusSessionIDForeignKey(t *testing.T) {
	matches := chatTableBlockRe.FindAllStringSubmatch(ddl.DDL, -1)
	if len(matches) == 0 {
		t.Fatal("expected at least one chat_* CREATE TABLE statement in schema.sql")
	}
	foundSession := false
	for _, m := range matches {
		table := m[1]
		body := strings.ToLower(m[2])
		if table == "chat_session_models" {
			foundSession = true
			if strings.Contains(body, "references `chat_msg_models`") || strings.Contains(body, "foreign key (`session_id`)") {
				t.Fatalf("chat_session_models must not declare bogus session_id FK to chat_msg_models:\n%s", m[0])
			}
		}
	}
	if !foundSession {
		t.Fatal("chat_session_models missing from schema.sql")
	}
}
