package result

import (
	"bytes"
	"strings"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
)

func TestFormattedUsesInstanceFormat(t *testing.T) {
	// Create a Result with JSON format
	var buf bytes.Buffer
	r := New(&buf, conf.FORMAT_JSON)
	r.AddRow(1, "user", "host", "ls", "", "", time.Now())
	r.End()
	out := buf.Bytes()
	s := string(out)

	// JSON result should start with "[" and end with "]"
	if !strings.HasPrefix(s, "[") {
		t.Fatalf("JSON formatted result should start with '[', got: %s", s)
	}
	if !strings.HasSuffix(s, "]") {
		t.Fatalf("JSON formatted result should end with ']', got: %s", s)
	}

	// Create a Result with non-JSON format — should NOT have brackets
	var buf2 bytes.Buffer
	r2 := New(&buf2, conf.FORMAT_COMMAND_LINE)
	r2.AddRow(1, "user", "host", "ls", "", "", time.Now())
	r2.End()
	out2 := buf2.Bytes()
	s2 := string(out2)

	if strings.HasSuffix(s2, "]") {
		t.Fatalf("Non-JSON formatted result should NOT end with ']', got: %s", s2)
	}
}

func TestFormattedEmptyJSON(t *testing.T) {
	var buf bytes.Buffer
	r := New(&buf, conf.FORMAT_JSON)
	r.End()
	out := buf.Bytes()
	s := string(out)

	// Even with no rows, should produce valid JSON array
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		t.Fatalf("Empty JSON result should be '[]' or '[\\n]', got: %q", s)
	}
}

func TestFormattedNonJSON(t *testing.T) {
	var buf bytes.Buffer
	r := New(&buf, conf.FORMAT_ALL)
	r.AddRow(1, "user", "host", "pwd", "123", "/home", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	r.End()
	out := buf.Bytes()

	if len(out) == 0 {
		t.Fatal("Formatted returned empty for non-JSON format with data")
	}
}

// Older versions read plain entries, so only what these can not hold is escaped.
func TestExportEscapesOnlyWhenNeeded(t *testing.T) {
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	tests := []struct{ user, command, want string }{
		{"user", "ls -l | grep 100%", "user host 0 %2Fsrc 2026-01-10T12:00:00+0000 ls -l | grep 100%"},
		{"john.doe", "ls", "john.doe host 0 %2Fsrc 2026-01-10T12:00:00+0000 ls"},
		{"user", "echo 1\necho 2", "% user host  %2Fsrc 2026-01-10T12:00:00+0000 echo%201%0Aecho%202"},
		{"John Doe", "ls", "% John%20Doe host  %2Fsrc 2026-01-10T12:00:00+0000 ls"},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		r := New(&buf, conf.FORMAT_EXPORT)
		r.AddRow(1, tt.user, "host", tt.command, "", "/src", at)
		r.End()
		if got := buf.String(); got != tt.want {
			t.Errorf("wrong export entry.\nWanted: %s\nGot   : %s", tt.want, got)
		}
	}
}
