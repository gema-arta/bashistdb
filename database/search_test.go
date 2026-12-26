package database

import (
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

// fill adds n commands, "ls 1" to "ls n", or n times the same one.
func fill(t *testing.T, db Database, n int, same bool) {
	t.Helper()
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO history(user, host, command, datetime, shellpid, workdir)
		SELECT 'user', 'host', iif(?, 'ls', 'ls ' || i), datetime(1700000000+i, 'unixepoch') || '+00:00', '42', '/tmp' FROM n`, n, same); err != nil {
		t.Fatal(err)
	}
}

// These searches look at every command in Go, which is slow enough. Of the
// rows that end up in no result they should read nothing but the command.
func TestSearchesReadLittleOfRowsTheyLeaveOut(t *testing.T) {
	const entries = 2000
	for _, tt := range []struct {
		name string
		same bool
		qp   conf.QueryParams
	}{
		{"regular expression without a match", false, conf.QueryParams{Type: conf.QUERY, Regex: true, Command: "^nothing$"}},
		{"fuzzy search with many executions of a command", true, conf.QueryParams{Type: conf.QUERY_FUZZY, Command: "ls"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, cleanup := newTestDB(t)
			defer cleanup()
			fill(t, db, entries, tt.same)
			tt.qp.User, tt.qp.Host = "%", "%"
			allocs := testing.AllocsPerRun(3, func() {
				if _, err := db.RunQuery(tt.qp); err != nil {
					t.Fatal(err)
				}
			})
			if perRow := allocs / entries; perRow > 10 {
				t.Errorf("a row that is left out should cost little, got %.1f allocations", perRow)
			}
		})
	}
}

// SQLite takes up to 32766 parameters in a query.
func TestRegexWithManyMatches(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const matches = 33000
	fill(t, db, matches, false)

	res, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "^ls [0-9]+$", Regex: true, Format: conf.FORMAT_ROWS})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(res), ",") + 1; n != matches {
		t.Errorf("wanted all %d matches, got %d", matches, n)
	}
}

func TestSearchesReturnWholeEntriesInOrder(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const late = "  1  2026-01-10T12:00:09+0000 git push\n"
	const early = "  1  2026-01-10T15:00:01+0300 git pull\n  2  2026-01-10T15:00:02+0300 ls\n  3  2026-01-10T15:00:03+0300 git push\n"
	addHistory(t, db, "one", late)
	addHistory(t, db, "two", early)

	expectQuery(t, db, "matches of a regular expression should come in chronological order",
		conf.QueryParams{Type: conf.QUERY, Command: "^git", Regex: true, Format: conf.FORMAT_LOG},
		"2026-01-10T15:00:01+0300 user@two [] git pull\n2026-01-10T15:00:03+0300 user@two [] git push\n2026-01-10T12:00:09+0000 user@one [] git push")
	expectQuery(t, db, "with -u each command should come once, by its latest execution",
		conf.QueryParams{Type: conf.QUERY, Command: "^git", Regex: true, Unique: true, Format: conf.FORMAT_LOG},
		"2026-01-10T15:00:01+0300 user@two [] git pull\n2026-01-10T12:00:09+0000 user@one [] git push")
	expectQuery(t, db, "fuzzy matches should come by score, then the latest first",
		conf.QueryParams{Type: conf.QUERY_FUZZY, Command: "git pul", Format: conf.FORMAT_LOG},
		"2026-01-10T15:00:01+0300 user@two [] git pull\n2026-01-10T12:00:09+0000 user@one [] git push")
	expectQuery(t, db, "no match should give no output",
		conf.QueryParams{Type: conf.QUERY, Command: "^nothing$", Regex: true, Format: conf.FORMAT_LOG}, "")
}
