package database

import (
	"bufio"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

// addHistory imports history lines as a host and returns the stats.
func addHistory(t *testing.T, db Database, host, history string) string {
	t.Helper()
	stats, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(history)), "user", host, "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}
	return stats
}

// expectQuery runs a query for all users and hosts and compares its output.
func expectQuery(t *testing.T, db Database, what string, qp conf.QueryParams, want string) {
	t.Helper()
	qp.User, qp.Host = "%", "%"
	got, err := db.RunQuery(qp)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if string(got) != want {
		t.Errorf("%s.\nWanted: %s\nGot   : %s", what, want, got)
	}
}

// Bash prints its history in the current time zone, so the same history looks
// different after moving to another one.
func TestSameInstantInAnotherTimeZoneIsADuplicate(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	addHistory(t, db, "host", "  1  2026-01-10T12:00:00+0000 make\n")

	const want = "Processed 1 entries, successful 0, failed 1."
	if stats := addHistory(t, db, "host", "  1  2026-01-10T15:00:00+0300 make\n"); stats != want {
		t.Errorf("wanted %q, got %q", want, stats)
	}
}

func TestQueriesAcrossTimeZones(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	addHistory(t, db, "host", "  1  2026-01-10T12:00:00+0000 at 12 utc\n  2  2026-01-10T13:00:00+0300 at 10 utc\n")

	const (
		first  = "2026-01-10T13:00:00+0300 user@host [] at 10 utc"
		second = "2026-01-10T12:00:00+0000 user@host [] at 12 utc"
	)
	expectQuery(t, db, "the latest command is the one that ran last",
		conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 1, Command: "%%", Format: conf.FORMAT_LOG}, second)
	expectQuery(t, db, "commands come in the order they ran and show the time where they ran",
		conf.QueryParams{Type: conf.QUERY, Command: "%%", Format: conf.FORMAT_LOG}, first+"\n"+second)
	expectQuery(t, db, "context comes in the order the commands ran",
		conf.QueryParams{Type: conf.QUERY_CONTENT, BeforeContent: 1, Command: "%at 12%", Format: conf.FORMAT_LOG}, first+"\n"+second)
}

func TestSameCommandInTheSameSecondOnTwoHosts(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	addHistory(t, db, "host1", "  1  2026-01-10T12:00:00+0000 uptime\n")
	addHistory(t, db, "host2", "  1  2026-01-10T12:00:00+0000 uptime\n")

	expectQuery(t, db, "each host has its own history",
		conf.QueryParams{Type: conf.QUERY, Command: "%%", Format: conf.FORMAT_LOG},
		"2026-01-10T12:00:00+0000 user@host1 [] uptime\n2026-01-10T12:00:00+0000 user@host2 [] uptime")
}

// oldDatabase creates a database file as an older bashistdb left it.
func oldDatabase(t *testing.T, schema string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.sqlite3")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return path
}

const schema22 = `
CREATE TABLE history (user TEXT, host TEXT, command TEXT, datetime DATETIME,
    shellpid TEXT DEFAULT '', workdir TEXT DEFAULT '', PRIMARY KEY (user, command, datetime));
CREATE INDEX HistoryDatetimeIdx ON history(datetime);
CREATE TABLE admin (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE connlog (datetime TEXT PRIMARY KEY, remote TEXT);
CREATE TABLE rlookup (ip TEXT PRIMARY KEY, reverse TEXT);
CREATE VIEW connections AS SELECT datetime, remote, reverse FROM connlog AS c LEFT JOIN rlookup AS r ON c.remote=r.ip;
INSERT INTO admin VALUES ('version', '2.2');
INSERT INTO history(rowid, user, host, command, datetime, shellpid, workdir) VALUES
    (3, 'user', 'host', 'make',  '2026-01-10 12:00:00+00:00', '42', '/src'),
    (5, 'user', 'host', 'west',  '2026-01-10 05:30:00-03:30', '', ''),
    (6, 'user', 'host', 'make',  '2026-01-10 15:00:00+03:00', '', ''),
    (9, 'user', 'host', 'plain', '2026-01-10 08:00:00', '', '');
`

// What the database above holds in terms of the current schema: ordered by
// time, row ids kept, the second record of the same execution of make gone.
const migrated22 = "00009 | 2026-01-10 08:00:00 +0000 UTC | user | host |  |  | plain\n" +
	"00005 | 2026-01-10 05:30:00 -0330 -0330 | user | host |  |  | west\n" +
	"00003 | 2026-01-10 12:00:00 +0000 UTC | user | host | 42 | /src | make"

// squeeze drops the padding of the "all" format.
func squeeze(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		fields := strings.Split(line, "|")
		for j := range fields {
			fields[j] = strings.TrimSpace(fields[j])
		}
		lines[i] = strings.Join(fields, " | ")
	}
	return strings.Join(lines, "\n")
}

func checkMigrated22(t *testing.T, db Database) {
	t.Helper()
	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_ALL})
	if err != nil {
		t.Fatal(err)
	}
	if s := squeeze(string(got)); s != migrated22 {
		t.Errorf("wrong history after the migration.\nWanted: %s\nGot   : %s", migrated22, s)
	}
}

func TestMigrateFrom22(t *testing.T) {
	path := oldDatabase(t, schema22)
	for i := 0; i < 2; i++ { // The second time there is nothing left to migrate.
		db, err := NewWithPath(path)
		if err != nil {
			t.Fatal(err)
		}
		checkMigrated22(t, db)
		_ = db.Close()
	}

	db, err := NewWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	const want = "Processed 1 entries, successful 1, failed 0."
	if stats := addHistory(t, db, "host2", "  1  2026-01-10T12:00:00+0000 make\n"); stats != want {
		t.Errorf("a migrated database should tell hosts apart: wanted %q, got %q", want, stats)
	}
	var indexes int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='HistoryDatetimeIdx'`).Scan(&indexes); err != nil || indexes != 1 {
		t.Errorf("the index on datetime should survive, got %d, %v", indexes, err)
	}
}

func TestMigrateFrom1(t *testing.T) {
	path := oldDatabase(t, `
CREATE TABLE history (user TEXT, host TEXT, command TEXT, datetime DATETIME, PRIMARY KEY (user, command, datetime));
CREATE TABLE admin (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE connlog (datetime TEXT, remote TEXT);
INSERT INTO admin VALUES ('version', '1');
INSERT INTO connlog VALUES ('2015-10-12 12:00:00+00:00', '127.0.0.1');
INSERT INTO history VALUES ('user', 'host', 'ls', '2015-10-12 12:00:00+03:00');
`)
	db, err := NewWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	expectQuery(t, db, "the history should survive all migrations",
		conf.QueryParams{Type: conf.QUERY, Command: "%%", Format: conf.FORMAT_LOG}, "2015-10-12T12:00:00+0300 user@host [] ls")
	var connections int
	if err := db.QueryRow(`SELECT count(*) FROM connections`).Scan(&connections); err != nil || connections != 1 {
		t.Errorf("the connection log should survive, got %d, %v", connections, err)
	}
}

// After an upgrade, every open shell runs the new version at its next prompt.
func TestMigrateConcurrently(t *testing.T) {
	path := oldDatabase(t, schema22)
	original := conf.Database
	t.Cleanup(func() { conf.Database = original })
	conf.Database = path

	const workers = 25
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() {
			db, err := New()
			if err == nil {
				_ = db.Close()
			}
			errs <- err
		}()
	}
	for i := 0; i < workers; i++ {
		if err := <-errs; err != nil {
			t.Error("migrating concurrently failed:", err)
		}
	}

	db, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	checkMigrated22(t, db)
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	path := oldDatabase(t, schema22+`UPDATE admin SET value='99' WHERE key='version';`)
	if db, err := NewWithPath(path); err == nil {
		_ = db.Close()
		t.Error("a database of a later version should not be opened")
	}
}
