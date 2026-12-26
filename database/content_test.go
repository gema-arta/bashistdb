package database

import (
	"encoding/json"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

const twoGroups = `  1  2026-01-10T12:00:00+0000 foo
  2  2026-01-10T12:00:01+0000 a
  3  2026-01-10T12:00:02+0000 b
  4  2026-01-10T12:00:03+0000 c
  5  2026-01-10T12:00:04+0000 foo
`

func TestContentQueryGroups(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, twoGroups)

	for _, tt := range []struct {
		name          string
		before, after int
		want          string
	}{
		{"groups apart", 0, 1, "1 foo\n2 a\n------------------\n5 foo"},
		{"groups side by side are one, as in grep", 2, 1, "1 foo\n2 a\n3 b\n4 c\n5 foo"},
		{"only matches", 0, 0, "1 foo\n------------------\n5 foo"},
	} {
		expectQuery(t, db, tt.name, conf.QueryParams{Type: conf.QUERY_CONTENT, Command: "%foo%",
			BeforeContent: tt.before, AfterContent: tt.after, Format: conf.FORMAT_COMMAND_LINE}, tt.want)
	}
}

func TestContentQueryForPrograms(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, twoGroups)
	qp := conf.QueryParams{Type: conf.QUERY_CONTENT, User: "%", Host: "%", Command: "%foo%", AfterContent: 1}

	qp.Format = conf.FORMAT_JSON
	res, err := db.RunQuery(qp)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Row int }
	if err := json.Unmarshal(res, &rows); err != nil || len(rows) != 3 {
		t.Errorf("groups should make one JSON array of 3 rows, got %d, %v:\n%s", len(rows), err, res)
	}

	qp.Format = conf.FORMAT_ROWS // The argument for -del
	expectQuery(t, db, "row ids should make one list", qp, "1,2,5")

	for _, format := range []string{conf.FORMAT_EXPORT, conf.FORMAT_BASH_HISTORY} {
		qp.Format = format
		if res, err := db.RunQuery(qp); err != nil || strings.Contains(string(res), "---") {
			t.Errorf("format %s should hold nothing but history, got %v:\n%s", format, err, res)
		}
	}
}

// SQLite takes up to 32766 parameters in a query.
func TestContentQueryWithManyMatches(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const matches = 33000
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO history(user, host, command, datetime)
		SELECT 'user', 'host', 'ls ' || i, datetime(1700000000+i, 'unixepoch') || '+00:00' FROM n`, matches); err != nil {
		t.Fatal(err)
	}

	res, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY_CONTENT, User: "%", Host: "%", Command: "%ls%",
		BeforeContent: 1, AfterContent: 1, Format: conf.FORMAT_COMMAND_LINE})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(res), "\n") + 1; n != matches {
		t.Errorf("each row should come once, wanted %d, got %d", matches, n)
	}
}
