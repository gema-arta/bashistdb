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
	r.AddRow(1, "user", "host", "ls", "", "", "", time.Now())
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
	r2.AddRow(1, "user", "host", "ls", "", "", "", time.Now())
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
	r.AddRow(1, "user", "host", "pwd", "123", "/home", "", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	r.End()
	out := buf.Bytes()

	if len(out) == 0 {
		t.Fatal("Formatted returned empty for non-JSON format with data")
	}
}

// The zone of a stored time has no name, and Time.String repeats the offset in its place.
func TestAllAndTimestampPrintTheOffsetOnce(t *testing.T) {
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.FixedZone("", 2*3600))
	tests := []struct {
		format string
		at     time.Time
		want   string
	}{
		{conf.FORMAT_ALL, at, "00001 | 2026-01-10 12:00:00 +0200 |       user |       host |    123 | /home | ls"},
		{conf.FORMAT_TIMESTAMP, at, "2026-01-10 12:00:00 +0200: ls"},
		{conf.FORMAT_TIMESTAMP, at.UTC(), "2026-01-10 10:00:00 +0000 UTC: ls"},
	}
	for _, test := range tests {
		var out bytes.Buffer
		r := New(&out, test.format)
		r.AddRow(1, "user", "host", "ls", "123", "/home", "", test.at)
		r.End()
		if out.String() != test.want {
			t.Errorf("%s:\nwanted %q\ngot    %q", test.format, test.want, out.String())
		}
	}
}

// Older versions read plain entries, so only what these can not hold is escaped.
func TestExportEscapesOnlyWhenNeeded(t *testing.T) {
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	tests := []struct{ user, command, exitcode, want string }{
		{"user", "ls -l | grep 100%", "", "user host 0 %2Fsrc 2026-01-10T12:00:00+0000 ls -l | grep 100%"},
		{"john.doe", "ls", "", "john.doe host 0 %2Fsrc 2026-01-10T12:00:00+0000 ls"},
		{"user", "echo 1\necho 2", "", "% user host  %2Fsrc 2026-01-10T12:00:00+0000 echo%201%0Aecho%202"},
		{"John Doe", "ls", "", "% John%20Doe host  %2Fsrc 2026-01-10T12:00:00+0000 ls"},
		{"user", "ls -l", "0", "%0 user host  %2Fsrc 2026-01-10T12:00:00+0000 ls%20-l"},
		{"user", "echo 1\necho 2", "130", "%130 user host  %2Fsrc 2026-01-10T12:00:00+0000 echo%201%0Aecho%202"},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		r := New(&buf, conf.FORMAT_EXPORT)
		r.AddRow(1, tt.user, "host", tt.command, "", "/src", tt.exitcode, at)
		r.End()
		if got := buf.String(); got != tt.want {
			t.Errorf("wrong export entry.\nWanted: %s\nGot   : %s", tt.want, got)
		}
	}
}

func TestRecentShowsTheTimeNextToTheCommand(t *testing.T) {
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.FixedZone("", 2*3600)) // As the clock showed it there.
	long := strings.Repeat("x", 60)
	for _, test := range []struct{ name, command, want string }{
		{"short", "bashistdb --help", "bashistdb --help                                   # rtime@ 2026-01-10 12:00:00"},
		{"not ASCII", "grep № prices | sort", "grep № prices | sort                               # rtime@ 2026-01-10 12:00:00"},
		{"long", long, long + " # rtime@ 2026-01-10 12:00:00"},
		{"many lines", "for i in 1 2\ndo ls; done", "for i in 1 2\ndo ls; done                                        # rtime@ 2026-01-10 12:00:00"},
	} {
		for _, color := range []bool{false, true} {
			want := test.want
			if color {
				want = strings.Replace(want, "2026-01-10 12:00:00", "\x1b[33m2026-01-10 12:00:00\x1b[0m", 1)
			}
			var out bytes.Buffer
			r := ForQuery(&out, conf.QueryParams{Format: conf.FORMAT_RECENT, Color: color})
			r.AddRow(8, "user", "host", test.command, "123", "/home", "", at)
			r.End()
			if out.String() != want {
				t.Errorf("%s, color %v:\nwanted %q\ngot    %q", test.name, color, want, out.String())
			}
		}
	}
}

func TestRecentShowsHowTheCommandEnded(t *testing.T) {
	const at, atColored = " # rtime@ 2026-01-10 12:00:00", " # rtime@ \x1b[33m2026-01-10 12:00:00\x1b[0m"
	pad, long := strings.Repeat(" ", 46), strings.Repeat("x", 60)
	tests := []struct{ command, exitcode, plain, colored string }{
		{"make", "", "make" + pad + at, "make" + pad + atColored}, // Not known
		{"make", "0", "make" + pad + at + " exit 0 ✅", "make" + pad + atColored + " exit 0 ✅"},
		{"make", "2", "make" + pad + at + " exit 2 ❌", "\x1b[31mmake\x1b[0m" + pad + atColored + " exit \x1b[31m2\x1b[0m ❌"},
		{"make", "130", "make" + pad + at + " exit 130 ❌", "\x1b[31mmake\x1b[0m" + pad + atColored + " exit \x1b[31m130\x1b[0m ❌"},
		{long, "1", long + at + " exit 1 ❌", "\x1b[31m" + long + "\x1b[0m" + atColored + " exit \x1b[31m1\x1b[0m ❌"},
		{"if true\nmake", "1", "if true\nmake" + pad + at + " exit 1 ❌",
			"\x1b[31mif true\nmake\x1b[0m" + pad + atColored + " exit \x1b[31m1\x1b[0m ❌"},
	}
	// Four letters each, but not four bytes: Russian, Greek, Georgian and Armenian.
	for _, mother := range []string{"мама", "μαμά", "დედა", "մայր"} {
		test := tests[2] // That of make
		test.command = mother
		test.plain = strings.Replace(test.plain, "make", mother, 1)
		test.colored = strings.Replace(test.colored, "make", mother, 1)
		tests = append(tests, test)
	}
	for _, test := range tests {
		for color, want := range map[bool]string{false: test.plain, true: test.colored} {
			var out bytes.Buffer
			r := ForQuery(&out, conf.QueryParams{Format: conf.FORMAT_RECENT, Color: color})
			r.AddRow(8, "user", "host", test.command, "123", "/home", test.exitcode, time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC))
			r.End()
			if out.String() != want {
				t.Errorf("%q, exit code %q, color %v:\nwanted %q\ngot    %q", test.command, test.exitcode, color, want, out.String())
			}
		}
	}
}

// Other formats go to files and programs, and have no colors.
func TestOnlyRecentHasColors(t *testing.T) {
	for _, format := range []string{conf.FORMAT_ALL, conf.FORMAT_BASH_HISTORY, conf.FORMAT_COMMAND_LINE, conf.FORMAT_EXPORT,
		conf.FORMAT_JSON, conf.FORMAT_LOG, conf.FORMAT_ROWS, conf.FORMAT_TIMESTAMP} {
		var out bytes.Buffer
		r := ForQuery(&out, conf.QueryParams{Format: format, Color: true})
		r.AddRow(8, "user", "host", "ls", "123", "/home", "1", time.Now())
		r.End()
		if strings.Contains(out.String(), "\x1b") {
			t.Errorf("%s should have no colors, got %q", format, out.String())
		}
	}
}
