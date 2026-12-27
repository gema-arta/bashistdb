package database

import (
	"bufio"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

// History timestamps have a second resolution, so commands run within the
// same second share one; rowid keeps them in execution order.
const sameSecondHistory = `  1  2015-10-12T12:00:00+0000 echo first
  2  2015-10-12T12:00:00+0000 echo second
  3  2015-10-12T12:00:00+0000 echo third
  4  2015-10-12T12:00:01+0000 echo fourth
  5  2015-10-12T12:00:01+0000 echo fifth
`

func loadHistory(t *testing.T, db Database, history string) {
	t.Helper()
	if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(history)), "user", "host", "", "", ""); err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}
}

func TestLastKKeepsOrderWithinSameSecond(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, sameSecondHistory)

	tests := []struct {
		kappa int
		want  string
	}{
		{5, "1 echo first\n2 echo second\n3 echo third\n4 echo fourth\n5 echo fifth"},
		{2, "4 echo fourth\n5 echo fifth"},
	}
	for _, tt := range tests {
		got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: tt.kappa, User: "user", Host: "host", Command: "%%", Format: conf.FORMAT_COMMAND_LINE})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tt.want {
			t.Errorf("lastk %d should return the most recent commands in chronological order.\nWanted: %s\nGot   : %s", tt.kappa, tt.want, got)
		}
	}
}

// The restore format rebuilds ~/.bash_history from this query, so the order matters.
func TestDefaultQueryIsChronological(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, "  1  2015-10-12T12:00:00+0000 newer\n")
	loadHistory(t, db, "  1  2015-10-11T12:00:00+0000 older\n")

	for _, qp := range []conf.QueryParams{
		{Type: conf.QUERY, User: "user", Host: "host", Command: "%%", Format: conf.FORMAT_COMMAND_LINE},
		{Type: conf.QUERY, User: "user", Host: "host", Command: "er$", Regex: true, Format: conf.FORMAT_COMMAND_LINE},
	} {
		got, err := db.RunQuery(qp)
		if err != nil {
			t.Fatal(err)
		}
		const want = "2 older\n1 newer"
		if string(got) != want {
			t.Errorf("history imported later should still come in order of time (regex: %v).\nWanted: %q\nGot   : %q", qp.Regex, want, got)
		}
	}
}

func TestLastKUniqueReturnsMostRecentExecution(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, `  1  2015-10-12T12:00:01+0000 git status
  2  2015-10-12T12:00:50+0000 ls
  3  2015-10-12T12:01:40+0000 git status
`)

	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 2, User: "user", Host: "host", Command: "%%", Unique: true, Format: conf.FORMAT_ROWS})
	if err != nil {
		t.Fatal(err)
	}
	// The last two distinct commands are ls and the latest git status.
	const want = "2,3"
	if string(got) != want {
		t.Errorf("lastk with unique should return the most recent execution of each command.\nWanted: %s\nGot   : %s", want, got)
	}
}

func TestContentQuerySameSecondNeighbours(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, sameSecondHistory)

	tests := []struct {
		name          string
		before, after int
		want          string
	}{
		{"after", 0, 1, "2 echo second\n3 echo third"},
		{"before", 1, 0, "1 echo first\n2 echo second"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qp := conf.QueryParams{Type: conf.QUERY_CONTENT, User: "user", Host: "host", Command: "%second%",
				BeforeContent: tt.before, AfterContent: tt.after, Format: conf.FORMAT_COMMAND_LINE}
			got, err := db.RunQuery(qp)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("content search should take neighbours in execution order.\nWanted: %s\nGot   : %s", tt.want, got)
			}
		})
	}
}

func TestDefaultQueryRegex(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(
		"  1  2015-10-12T12:00:00+0000 git commit -m fix\n"+
			"  2  2015-10-12T12:00:01+0000 git status\n"+
			"  3  2015-10-12T12:00:02+0000 echo hello\n",
	)), "user", "host", "42", "/work/app", ""); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		qp   conf.QueryParams
		want string
	}{
		{
			name: "plain regex",
			qp:   conf.QueryParams{Type: conf.QUERY, User: "user", Host: "host", Command: `^git (commit|status)`, Regex: true, Format: conf.FORMAT_COMMAND_LINE},
			want: "1 git commit -m fix\n2 git status",
		},
		{
			name: "unique regex with session and workdir filters",
			qp:   conf.QueryParams{Type: conf.QUERY, User: "user", Host: "host", Command: `commit`, Regex: true, Unique: true, Session: "42", Workdir: "%app%", Format: conf.FORMAT_COMMAND_LINE},
			want: "1 git commit -m fix",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := db.RunQuery(tt.qp)
			if err != nil {
				t.Fatalf("DefaultQuery failed: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("wanted %q, got %q", tt.want, string(got))
			}
		})
	}
}

func TestContentQueryRegexAndOverlap(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, sameSecondHistory)

	// Regex with filters should succeed without extra SQL args.
	qp := conf.QueryParams{
		Type:          conf.QUERY_CONTENT,
		User:          "user",
		Host:          "host",
		Command:       `echo (second|third)`,
		Regex:         true,
		BeforeContent: 1,
		AfterContent:  1,
		Format:        conf.FORMAT_COMMAND_LINE,
	}
	got, err := db.RunQuery(qp)
	if err != nil {
		t.Fatalf("ContentQuery regex failed: %v", err)
	}
	const want = "1 echo first\n2 echo second\n3 echo third\n4 echo fourth"
	if string(got) != want {
		t.Errorf("overlapping content windows should merge cleanly.\nWanted: %q\nGot   : %q", want, string(got))
	}
}

func TestAddFromBufferWithoutTrailingNewline(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()

	in := "  1  2015-10-12T12:00:00+0000 echo first\n  2  2015-10-12T12:00:01+0000 echo last"
	stats, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(in)), "user", "host", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}
	const wantStats = "Processed 2 entries, successful 2, failed 0."
	if stats != wantStats {
		t.Errorf("wrong stats: wanted %q, got %q", wantStats, stats)
	}
	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "user", Host: "host", Command: "%%", Format: conf.FORMAT_COMMAND_LINE})
	if err != nil {
		t.Fatal(err)
	}
	const want = "1 echo first\n2 echo last"
	if string(got) != want {
		t.Errorf("wanted %q, got %q", want, string(got))
	}
}
