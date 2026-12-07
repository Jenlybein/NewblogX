package mysql

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestViolationEventScoreSchemaContract is a unit-tier gate canary for BUG-053 (#422):
// verifies violationEventRow.Score stays an integer field mapped to user_violation_events,
// and schema.sql defines `score` as BIGINT/INT consistently with blank-line separation
// before `CREATE TABLE IF NOT EXISTS \`user_violation_events\“.
func TestViolationEventScoreSchemaContract(t *testing.T) {
	t.Parallel()

	var row violationEventRow
	if row.TableName() != "user_violation_events" {
		t.Fatalf("unexpected table name %q", row.TableName())
	}
	field, ok := reflect.TypeOf(row).FieldByName("Score")
	if !ok {
		t.Fatal("violationEventRow missing Score field")
	}
	if field.Type.Kind() != reflect.Int {
		t.Fatalf("violationEventRow.Score expected int (GORM bigint on 64-bit), got %s", field.Type)
	}

	schemaPath := filepath.Join("..", "..", "..", "platform", "mysql", "ddl", "schema.sql")
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read schema.sql: %v", err)
	}
	sql := strings.ReplaceAll(string(raw), "\r\n", "\n")
	header := "CREATE TABLE IF NOT EXISTS `user_violation_events`"
	idx := strings.Index(sql, header)
	if idx < 0 {
		t.Fatalf("schema.sql missing %s", header)
	}
	// Regression check: previous CREATE TABLE block must be separated by a blank line.
	prefix := strings.TrimRight(sql[:idx], " \t")
	if !strings.HasSuffix(prefix, "\n\n") {
		lines := strings.Split(prefix, "\n")
		prev := ""
		if len(lines) > 0 {
			prev = strings.TrimSpace(lines[len(lines)-1])
		}
		if !strings.HasPrefix(prev, "--") {
			t.Fatalf("expected blank line or comment before user_violation_events in schema.sql, got trailing %q", prev)
		}
	}
	rest := sql[idx:]
	end := strings.Index(rest, ";")
	if end < 0 {
		t.Fatal("unterminated CREATE TABLE for user_violation_events")
	}
	tableDef := strings.ToLower(rest[:end])
	if !strings.Contains(tableDef, "`score` bigint") {
		t.Fatalf("user_violation_events.score drifted from GORM default bigint:\n%s", rest[:end])
	}
}
