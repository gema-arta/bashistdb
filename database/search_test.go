package database

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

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

// SQLite's LIKE knows the case of ASCII letters only.
func TestSearchesIgnoreTheCaseOfAllLetters(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	words := []struct{ word, search string }{
		{"Hello", "hELLO"},
		{"Привет", "пРИВЕТ"},
		{"Κόσμος", "κΌΣΜΟΣ"},
		{"გამარჯობა", "ᲒᲐᲛᲐᲠᲯᲝᲑᲐ"},
		{"Աշխարհ", "աՇԽԱՐՀ"},
	}
	for i, w := range words {
		addRecord(t, db, w.word, w.word+"-1", "echo "+w.word, time.Date(2026, 1, 10, 12, 0, i, 0, time.UTC), "42", "/tmp/"+w.word, "")
	}
	for _, w := range words {
		for name, qp := range map[string]conf.QueryParams{
			"default":       {Type: conf.QUERY, Command: "%" + w.search + "%"},
			"unique":        {Type: conf.QUERY, Command: "%" + w.search + "%", Unique: true},
			"last":          {Type: conf.QUERY_LASTK, Command: "%" + w.search + "%", Kappa: 9},
			"last, unique":  {Type: conf.QUERY_LASTK, Command: "%" + w.search + "%", Kappa: 9, Unique: true},
			"top":           {Type: conf.QUERY_TOPK, Command: "%" + w.search + "%", Kappa: 9},
			"users":         {Type: conf.QUERY_USERS, Command: "%" + w.search + "%"},
			"content":       {Type: conf.QUERY_CONTENT, Command: "%" + w.search + "%"},
			"user":          {Type: conf.QUERY, Command: "%", User: w.search},
			"host":          {Type: conf.QUERY, Command: "%", Host: w.search + "-_"},
			"folder":        {Type: conf.QUERY, Command: "%", Workdir: "%/" + w.search + "%"},
			"user, regex":   {Type: conf.QUERY, Command: "^echo", Regex: true, User: w.search},
			"user, fuzzy":   {Type: conf.QUERY_FUZZY, Command: "echo", User: w.search, Kappa: 9},
			"user, content": {Type: conf.QUERY_CONTENT, Command: "%", User: w.search},
		} {
			if qp.User == "" {
				qp.User = "%"
			}
			if qp.Host == "" {
				qp.Host = "%"
			}
			got, err := db.RunQuery(qp)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, other := range words {
				if found := strings.Contains(string(got), other.word); found != (other == w) {
					t.Errorf("%s: searching for %s, found %s: %v", name, w.search, other.word, found)
				}
			}
		}
	}
}

// But for the case of letters, searches should find what LIKE finds. The
// letter that is not ASCII is always in lower case here.
func TestSearchesUnderstandPatternsAsLikeDoes(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	random := rand.New(rand.NewPCG(1, 2))
	text := func(from string) string {
		letters, b := []rune(from), strings.Builder{}
		for range 1 + random.IntN(5) {
			b.WriteRune(letters[random.IntN(len(letters))])
		}
		return b.String()
	}
	const special = `aAп%_\*?[]^-`
	for i := range 500 {
		s := text(special + "ппп")
		addRecord(t, db, s, "host", s, time.Date(2026, 1, 10, 12, 0, i, 0, time.UTC), "", "", "")
	}
	matches := 0
	for range 1500 {
		pattern := text(special+"%%%___") + "п" + text(special+"%%%___")
		for condition, qp := range map[string]conf.QueryParams{
			`command LIKE ? ESCAPE '\'`: {Type: conf.QUERY, User: "%", Host: "%", Command: pattern},
			`user LIKE ?`:               {Type: conf.QUERY, User: pattern, Host: "%", Command: "%"},
		} {
			var want string
			if err := db.QueryRow(`SELECT coalesce(group_concat(line, char(10)), '') FROM
				(SELECT rowid || ' ' || command AS line FROM history WHERE `+condition+` ORDER BY rowid)`, pattern).Scan(&want); err != nil {
				t.Fatal(err)
			}
			got, err := db.RunQuery(qp)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Fatalf("%s with %q\nWanted: %q\nGot   : %q", condition, pattern, want, got)
			}
			if want != "" {
				matches++
			}
		}
	}
	if matches < 500 {
		t.Errorf("only %d of the patterns match anything, that is no test", matches)
	}
}

// The names of users and hosts may have the wildcards of LIKE in them.
func TestSearchesTakeLiteralNames(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	names := []string{"web_1", "webX1", "web%1", `web\_1`, "Ünal_1", "ÜnalX1"}
	for i, name := range names {
		addRecord(t, db, name, "host", "command", time.Date(2026, 1, 10, 12, 0, i, 0, time.UTC), "", "", "")
		addRecord(t, db, "user", name, "command", time.Date(2026, 1, 10, 13, 0, i, 0, time.UTC), "", "", "")
	}
	for i, name := range names {
		user := conf.QueryParams{User: name, Host: "host", LiteralUser: true}
		host := conf.QueryParams{User: "user", Host: name, LiteralHost: true}
		for row, qp := range map[int]conf.QueryParams{2*i + 1: user, 2*i + 2: host} {
			for _, qp.Type = range []string{conf.QUERY, conf.QUERY_LASTK, conf.QUERY_CONTENT, conf.QUERY_FUZZY} {
				qp.Kappa, qp.Command, qp.Format = 9, "%", conf.FORMAT_ROWS
				if qp.Type == conf.QUERY_FUZZY {
					qp.Command = "command"
				}
				expectRows(t, db, name+", "+qp.Type, qp, strconv.Itoa(row))
			}
		}
	}
	expectRows(t, db, "a pattern", conf.QueryParams{Type: conf.QUERY, User: "web_1", Host: "host", Command: "%", Format: conf.FORMAT_ROWS}, "1,3,5")
}

func expectRows(t *testing.T, db Database, what string, qp conf.QueryParams, want string) {
	t.Helper()
	if got, err := db.RunQuery(qp); err != nil || string(got) != want {
		t.Errorf("%s: wanted rows %s, got %s, %v", what, want, got, err)
	}
}
