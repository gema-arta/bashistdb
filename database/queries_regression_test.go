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
	if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(history)), "user", "host", "", ""); err != nil {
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
		got, err := db.LastK(conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: tt.kappa, User: "user", Host: "host", Command: "%%", Format: conf.FORMAT_COMMAND_LINE})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tt.want {
			t.Errorf("lastk %d should return the most recent commands in chronological order.\nWanted: %s\nGot   : %s", tt.kappa, tt.want, got)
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

	got, err := db.LastK(conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 2, User: "user", Host: "host", Command: "%%", Unique: true, Format: conf.FORMAT_ROWS})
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
			got, err := db.ContentQuery(qp)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("content search should take neighbours in execution order.\nWanted: %s\nGot   : %s", tt.want, got)
			}
		})
	}
}
