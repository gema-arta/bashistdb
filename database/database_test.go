// Copyright (c) 2015-2026, Marios Andreopoulos.
//
// This file is part of bashistdb.
//
// 	Bashistdb is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// 	Bashistdb is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// 	You should have received a copy of the GNU General Public License
// along with bashistdb.  If not, see <http://www.gnu.org/licenses/>.

package database

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	l "log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/internal/netfs"
)

func TestNew(t *testing.T) {
	conf.Database = filepath.Join(t.TempDir(), "test.sqlite3")
	testdb, err := New()
	if err != nil {
		l.Fatalln(err)
	}
	defer func() { _ = testdb.Close() }()

	tt := time.Date(2015, 1, 1, 1, 1, 0, 0, time.UTC)
	addRecord(t, testdb, "user1", "host1", "htop", tt, "", "", "")

	// Test add from buffer: default (history pipe) import:
	// also test for duplicate records
	br := bufio.NewReader(bytes.NewReader(entriesDefault))
	stats, err := testdb.AddFromBuffer(br, "user", "test", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed: ", err.Error())
	}
	if stats != entriesDefaultExpect {
		t.Fatalf("AddFromBuffer returned wrong stats.\n"+
			"Wanted: %s\nGot   : %s", entriesDefaultExpect, stats)
	}

	// Test add from buffer, restore (bashist export) format:
	// also test for bad records
	br = bufio.NewReader(bytes.NewReader(entriesImport))
	stats, err = testdb.AddFromBuffer(br, "", "", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed: ", err.Error())
	}
	if stats != entriesImportExpect {
		t.Fatalf("AddFromBuffer returned wrong stats.\n"+
			"Wanted: %s\nGot   : %s", entriesImportExpect, stats)
	}

	// Test log connection
	na, _ := net.ResolveTCPAddr("tcp", "localhost:25625")
	err = testdb.LogConn(na)
	if err != nil {
		t.Fatal("LogConn failed.")
	}

	// Test some of migration
	_ = testdb.Close()
	testdb, err = New()
	if err != nil {
		l.Fatalln(err)
	}

	const (
		_ = iota
		OK
		ER
	)

	queries := []struct {
		params conf.QueryParams
		expect int
		want   string
		test   string
	}{
		{ // TopK
			params: conf.QueryParams{Type: conf.QUERY_TOPK, Kappa: 2, User: "user1", Host: "host1", Command: "%%"},
			expect: OK,
			want:   "4 | topk 1\n" + "3 | topk 2",
			test:   "topk",
		},
		{ // TopK with global
			params: conf.QueryParams{Type: conf.QUERY_TOPK, Kappa: 2, User: "%", Host: "%", Format: conf.FORMAT_COMMAND_LINE, Command: "%%"},
			expect: OK,
			want:   "7 | topk 1\n" + "4 | topk 2",
			test:   "topk global",
		},
		{ // default query
			params: conf.QueryParams{Type: conf.QUERY, User: "user1", Host: "host1", Format: conf.FORMAT_COMMAND_LINE, Command: "%default%"},
			expect: OK,
			want:   "18 default query\n" + "19 default query",
			test:   "default query",
		},
		{ // default query with unique (each command by its most recent execution)
			params: conf.QueryParams{Type: conf.QUERY, User: "user1", Host: "host1", Format: conf.FORMAT_COMMAND_LINE, Command: "%default%", Unique: true},
			expect: OK,
			want:   "19 default query",
			test:   "default query unique",
		},
		{ // users
			params: conf.QueryParams{Type: conf.QUERY_USERS, User: "%", Host: "%", Format: conf.FORMAT_COMMAND_LINE, Command: "%%", Unique: true},
			expect: OK,
			want:   "Unique user-hosts pairs:\n" + "user@test\n" + "user1@host1\n" + "user1@host2\n" + "user2@host1\n" + "user3@host2",
			test:   "users",
		},
		{ // users at host
			params: conf.QueryParams{Type: conf.QUERY_USERS, User: "%", Host: "host2", Format: conf.FORMAT_COMMAND_LINE, Command: "%%", Unique: true},
			expect: OK,
			want:   "Unique user-hosts pairs:\n" + "user1@host2\n" + "user3@host2",
			test:   "users at host",
		},
		{ // row
			params: conf.QueryParams{Type: conf.QUERY_ROW, Kappa: 20, User: "user1", Host: "host1", Command: "%%"},
			expect: OK,
			want:   "row 20",
			test:   "row",
		},
		{ // delete rows
			params: conf.QueryParams{Type: conf.DELETE, Rows: []int{21, 22, 10000}},
			expect: OK,
			want:   "Deleted 2 of 3 rows.",
			test:   "delete rows",
		},
		{ // none of the rows exists
			params: conf.QueryParams{Type: conf.DELETE, Rows: []int{21, 10000}},
			expect: ER,
			want:   "",
			test:   "delete rows that do not exist",
		},
		{ // check row deleted
			params: conf.QueryParams{Type: conf.QUERY_ROW, Kappa: 21, User: "user1", Host: "host1", Command: "%%"},
			expect: ER,
			want:   "",
			test:   "check deleted rows",
		},
		{ // LastK
			params: conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 2, User: "%", Host: "%", Format: conf.FORMAT_COMMAND_LINE, Command: "%%"},
			expect: OK,
			want:   "24 lastk 2\n" + "25 lastk 2",
			test:   "lastk",
		},
		{ // LastK unique (each command by its most recent execution)
			params: conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 2, User: "%", Host: "%", Format: conf.FORMAT_COMMAND_LINE, Command: "%%", Unique: true},
			expect: OK,
			want:   "23 lastk 1\n" + "25 lastk 2",
			test:   "lastk unique",
		},
		{ // Unkown Command
			params: conf.QueryParams{Type: "bad command", Kappa: 2, User: "%", Host: "%", Format: conf.FORMAT_COMMAND_LINE, Command: "%%", Unique: true},
			expect: ER,
			want:   "",
			test:   "unknown command",
		},
		{ // demo
			params: conf.QueryParams{Type: conf.QUERY_DEMO, User: "%", Host: "%", Format: conf.FORMAT_COMMAND_LINE, Command: "%%"},
			expect: OK,
			want:   demoResponse,
			test:   "demo",
		},
	}

	for _, v := range queries {
		res, err := testdb.RunQuery(v.params)
		switch v.expect {
		case OK:
			if err != nil {
				t.Fatal(err.Error())
			}
			if string(res) != v.want {
				t.Fatalf("Test '%s'\nWanted: %s\nGot   : %s",
					v.test, v.want, string(res))
			}
		case ER:
			if err == nil {
				t.Fatalf("Test '%s' should have returned error. "+
					"Instead  returned: %s.", v.test, string(res))
			}
		}
	}
}

// Test add from buffer, default format
// Out of 5, 4 are accepted, one is duplicate.
var entriesDefault = []byte(`99  2015-10-12T12:00:00+0000 ls
100  2015-10-12T12:00:05+0000 git status
101  2015-10-12T12:00:10+0000 go run bashistdb.go --local -db test.sqlite3 -format rows -lastk 40
102  2015-10-12T12:00:15+0000 history
103  2015-10-12T12:00:15+0000 history
`)
var entriesDefaultExpect = "Processed 5 entries, successful 4, failed 1."

// Test add from buffer, export format
// Out of 18, 17 are accepted, one is bad.
var entriesImport = []byte(`user1 host1 2015-10-12T12:00:40+0000 topk
user1 host1 2015-10-12T12:00:41+0000 topk 1
user1 host1 2015-10-12T12:00:42+0000 topk 1
user1 host1 2015-10-12T12:00:43+0000 topk 1
user1 host1 2015-10-12T12:00:44+0000 topk 1
user2 host1 2015-10-12T12:00:45+0000 topk 1
user2 host1 2015-10-12T12:00:46+0000 topk 1
user3 host2 2015-10-12T12:00:47+0000 topk 1
user1 host2 2015-10-12T12:00:48+0000 topk 2
user1 host1 2015-10-12T12:00:49+0000 topk 2
user1 host1 2015-10-12T12:00:50+0000 topk 2
user1 host1 2015-10-12T12:00:55+0000 topk 2
user1 host1 2015-10-12T12:01:40+0000 default query
user1 host1 2015-10-12T12:01:50+0000 default query
user1 host1 2015-10-12T12:02:40+0000 row 20
user1 host1 2015-10-12T12:02:45+0000 delete 21
user1 host1 2015-10-12T12:02:50+0000 delete 22
user1 host1 2015-10-12T12:03:40+0000 lastk 1
user1 host1 2015-10-12T12:03:45+0000 lastk 2
user1 host1 2015-10-12T12:03:50+0000 lastk 2
user1 host1 nodate command
`)
var entriesImportExpect = "Processed 21 entries, successful 20, failed 1."

var demoResponse = `There are 23 command lines (12 unique) in your database from 5 users across 3 hosts.

Top-15 commands for user %@%:
7 | topk 1
4 | topk 2
2 | lastk 2
2 | default query
1 | topk
1 | row 20
1 | ls
1 | lastk 1
1 | htop
1 | history
1 | go run bashistdb.go --local -db test.sqlite3 -format rows -lastk 40
1 | git status

Last 10 commands user %@% ran:
14 topk 2
15 topk 2
16 topk 2
17 topk 2
18 default query
19 default query
20 row 20
23 lastk 1
24 lastk 2
25 lastk 2`

// newTestDB creates a fresh test database and returns it with cleanup function.
func newTestDB(t *testing.T) (Database, func()) {
	t.Helper()
	db, err := NewWithPath(filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	return db, func() { _ = db.Close() }
}

// addRecord adds an entry as it is, even one that no line of history would result in.
func addRecord(t *testing.T, db Database, user, host, command string, at time.Time, shellpid, workdir, exitcode string) {
	t.Helper()
	_, offset := at.Zone()
	if _, err := db.insert.Exec(user, host, command, at.UTC(), shellpid, workdir, offset, exitCode(exitcode)); err != nil {
		t.Fatal(err)
	}
}

// expectPermissions checks who may read a database that is open.
func expectPermissions(t *testing.T, what, path string, want os.FileMode) {
	t.Helper()
	for _, f := range []string{path, path + "-wal"} {
		info, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: wanted %v for %s, got %v", what, want, filepath.Base(f), got)
		}
	}
}

// History holds secrets now and then; other users have no business reading it.
func TestNewDatabaseIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such permissions")
	}
	for _, format := range []string{"%s", "%s?cache=private", "file:%s", "file://%s?mode=rwc"} {
		path := filepath.Join(t.TempDir(), "new.sqlite3")
		db, err := NewWithPath(fmt.Sprintf(format, path))
		if err != nil {
			t.Fatal(err)
		}
		expectPermissions(t, fmt.Sprintf(format, "a new database"), path, 0600)
		_ = db.Close()
	}
}

// Older versions went by the umask, which usually lets everyone read.
func TestUpgradeMakesDatabasePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such permissions")
	}
	path := oldDatabase(t, schema22)
	open := func(before os.FileMode) Database {
		if err := os.Chmod(path, before); err != nil {
			t.Fatal(err)
		}
		db, err := NewWithPath(path)
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open(0644)
	expectPermissions(t, "after the upgrade", path, 0600)
	_ = db.Close()

	db = open(0640)
	defer func() { _ = db.Close() }()
	expectPermissions(t, "shared by its owner since", path, 0640)
}

func TestDeleteRowsOnClosedDB(t *testing.T) {
	db, cleanup := newTestDB(t)
	cleanup() // closes the DB

	// DeleteRows on a closed database should return an error, not panic.
	_, err := db.RunQuery(conf.QueryParams{Type: conf.DELETE, Rows: []int{1, 2, 3}})
	if err == nil {
		t.Fatal("DeleteRows on closed DB should return error")
	}
}

func TestAddFromBufferOnClosedDB(t *testing.T) {
	db, cleanup := newTestDB(t)
	cleanup() // closes the DB

	// AddFromBuffer on a closed database should return an error, not silently succeed.
	r := bufio.NewReader(bytes.NewReader([]byte("1 2015-10-12T12:00:00+0000 ls\n")))
	_, err := db.AddFromBuffer(r, "user", "host", "", "", "")
	if err == nil {
		t.Fatal("AddFromBuffer on closed DB should return error")
	}
}

// Shells starting together for the first time open a database that does not
// exist yet in several processes at once.
func TestNewConcurrentlyOnNewDatabase(t *testing.T) {
	original := conf.Database
	t.Cleanup(func() { conf.Database = original })
	conf.Database = filepath.Join(t.TempDir(), "new.sqlite3")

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
			t.Error("opening a new database concurrently failed:", err)
		}
	}
}

// The server logs connections from its handler goroutines, i.e. concurrently.
func TestLogConnConcurrently(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	// A known reverse name spares the test a real name lookup.
	if _, err := db.Exec(`INSERT INTO rlookup VALUES ('127.0.0.1', 'localhost')`); err != nil {
		t.Fatal(err)
	}

	const conns = 200
	errs := make(chan error, conns)
	for i := 0; i < conns; i++ {
		go func() {
			errs <- db.LogConn(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 25625})
		}()
	}
	for i := 0; i < conns; i++ {
		if err := <-errs; err != nil {
			t.Error("logging connections concurrently failed:", err)
		}
	}

	var n int
	if err := db.QueryRow(`SELECT count(*) FROM connlog`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != conns {
		t.Errorf("every connection should get its own row, got %d of %d", n, conns)
	}
}

func TestContentQueryEmptyHits(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()

	// Insert some data
	br := bufio.NewReader(bytes.NewReader(entriesDefault))
	_, err := db.AddFromBuffer(br, "user", "test", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}

	// Query for something that matches nothing — should not panic
	qp := conf.QueryParams{
		Type:          conf.QUERY_CONTENT,
		User:          "user",
		Host:          "test",
		Command:       "%nonexistent_command_xyz%",
		BeforeContent: 2,
		AfterContent:  2,
		Format:        conf.FORMAT_COMMAND_LINE,
	}
	res, err := db.RunQuery(qp)
	if err != nil {
		t.Fatal("ContentQuery with no matches should not error:", err)
	}
	if len(res) != 0 {
		t.Fatalf("ContentQuery with no matches should return empty, got: %s", string(res))
	}
}

func TestContentQueryParameterized(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()

	// Insert data
	br := bufio.NewReader(bytes.NewReader(entriesDefault))
	_, err := db.AddFromBuffer(br, "user", "test", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}

	// Content query with a match — regression test for parameterized SQL
	qp := conf.QueryParams{
		Type:          conf.QUERY_CONTENT,
		User:          "user",
		Host:          "test",
		Command:       "%ls%",
		BeforeContent: 1,
		AfterContent:  1,
		Format:        conf.FORMAT_COMMAND_LINE,
	}
	res, err := db.RunQuery(qp)
	if err != nil {
		t.Fatal("ContentQuery failed:", err)
	}
	if len(res) == 0 {
		t.Fatal("ContentQuery should have found results for 'ls'")
	}
}

func TestScanErrorsHappyPath(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()

	// Insert data
	br := bufio.NewReader(bytes.NewReader(entriesDefault))
	_, err := db.AddFromBuffer(br, "user", "test", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}

	// Run all query types to ensure scan error checking doesn't break happy path
	queries := []conf.QueryParams{
		{Type: conf.QUERY_TOPK, Kappa: 5, User: "user", Host: "test", Command: "%%", Format: conf.FORMAT_COMMAND_LINE},
		{Type: conf.QUERY_LASTK, Kappa: 5, User: "user", Host: "test", Command: "%%", Format: conf.FORMAT_COMMAND_LINE},
		{Type: conf.QUERY, User: "user", Host: "test", Command: "%%", Format: conf.FORMAT_COMMAND_LINE},
		{Type: conf.QUERY_USERS, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_COMMAND_LINE},
	}
	for _, qp := range queries {
		_, err := db.RunQuery(qp)
		if err != nil {
			t.Fatalf("Query type %s failed: %v", qp.Type, err)
		}
	}
}

// Bash prints a command that spans several lines with the line number and
// the timestamp on its first line only; a here-document may hold empty lines.
const multiLineHistory = `  1  2015-10-12T12:00:00+0000 for f in *.go; do
  gofmt -w "$f"
done
  2  2015-10-12T12:00:05+0000 cat <<EOF
hello

world
EOF
  3  2015-10-12T12:00:10+0000 ls

`

func TestAddFromBufferKeepsMultiLineCommands(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()

	stats, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(multiLineHistory)), "user", "host", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}
	// Entries are counted, not lines; the empty line at the end belongs to no command.
	const wantStats = "Processed 3 entries, successful 3, failed 0."
	if stats != wantStats {
		t.Errorf("wrong stats.\nWanted: %s\nGot   : %s", wantStats, stats)
	}

	const want = "1 for f in *.go; do\n  gofmt -w \"$f\"\ndone\n2 cat <<EOF\nhello\n\nworld\nEOF\n3 ls"
	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "user", Host: "host", Command: "%%", Format: conf.FORMAT_COMMAND_LINE})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("multi-line commands should be stored whole.\nWanted: %q\nGot   : %q", want, got)
	}

	res, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "user", Host: "host", Command: "%<<EOF%", Format: conf.FORMAT_JSON})
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Command string }
	if err := json.Unmarshal(res, &rows); err != nil {
		t.Fatalf("a multi-line command should still give valid JSON: %v\nGot: %s", err, res)
	}
	if len(rows) != 1 || rows[0].Command != "cat <<EOF\nhello\n\nworld\nEOF" {
		t.Errorf("wrong JSON row: %+v", rows)
	}
}

func TestAddFromBufferKnowsExportLinesAfterMultiLineCommands(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()

	in := `  1  2015-10-12T12:00:00+0000 echo one
and two
alice host1 123 %2Fhome%2Falice 2015-10-12T12:00:05+0000 echo exported
`
	stats, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(in)), "user", "host", "", "", "")
	if err != nil {
		t.Fatal("AddFromBuffer failed:", err)
	}
	if stats != "Processed 2 entries, successful 2, failed 0." {
		t.Errorf("an export entry right after a multi-line command is an entry of its own, got: %s", stats)
	}
	for user, want := range map[string]string{"user": "1 echo one\nand two", "alice": "2 echo exported"} {
		got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: user, Host: "%", Command: "%%", Format: conf.FORMAT_COMMAND_LINE})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s: wanted %q, got %q", user, want, got)
		}
	}
}

func journalMode(t *testing.T, db Database) string {
	t.Helper()
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	return mode
}

// With write-ahead logging, two computers that write to the same database would damage it.
func TestNoWALOnNetworkFileSystems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.sqlite3")
	local, err := NewWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	addHistory(t, local, "host", "  1  2026-01-10T12:00:00+0000 make\n")
	if got := journalMode(t, local); got != "wal" {
		t.Errorf("a local database should use wal, got %s", got)
	}

	t.Cleanup(func() { onNetwork = netfs.Remote })
	onNetwork = func(file string) bool { return filepath.Base(file) == "shared.sqlite3" }
	go func() { // The mode can not change as long as somebody uses the database.
		time.Sleep(200 * time.Millisecond)
		_ = local.Close()
	}()
	for _, path := range []string{path, filepath.Join(t.TempDir(), "shared.sqlite3")} {
		db, err := NewWithPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := journalMode(t, db); got != "delete" {
			t.Errorf("a database on a network file system should not use wal, got %s", got)
		}
		addHistory(t, db, "host", "  1  2026-01-10T12:00:00+0000 make\n  2  2026-01-10T12:00:01+0000 ls\n")
		expectQuery(t, db, "the commands should be there", conf.QueryParams{Type: conf.QUERY, Command: "%%", Format: conf.FORMAT_LOG},
			"2026-01-10T12:00:00+0000 user@host [] make\n2026-01-10T12:00:01+0000 user@host [] ls")
		_ = db.Close()
	}

	// To the computer that shares the folder, the same file is a local one.
	onNetwork = func(string) bool { return false }
	db, err := NewWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if got := journalMode(t, db); got != "delete" {
		t.Errorf("the database should stay as others need it, got %s", got)
	}
}

// The history command numbers its entries one by one. Any other line belongs to
// a command, whatever it looks like.
func TestAddFromPromptKeepsCommandsWhole(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const (
		export = "cat <<E\nweb srv 2026-01-09T12:00:00+0000 started\n\n% u h   2026-01-09T12:00:00+0000 ls\nE"
		old    = "cat <<E\n    3  2026-01-09T12:00:00+0000 rm x\n    4  2026-01-09T12:00:01+0000 rm y\nE"
		in     = "    8  2026-01-10T12:00:00+0000 " + export + "\n    9  2026-01-10T12:00:01+0000 " + old + "\n   10  2026-01-10T12:00:02+0000 ls\n"
	)
	stats, err := db.AddFromPrompt(bufio.NewReader(strings.NewReader(in)), "user", "host", "42", "/", "0")
	if want := "Processed 3 entries, successful 3, failed 0."; err != nil || stats != want {
		t.Errorf("wanted %q, got %q, %v", want, stats, err)
	}
	for i, want := range []string{export, old, "ls"} {
		expectQuery(t, db, "commands should be stored whole", conf.QueryParams{Type: conf.QUERY_ROW, Kappa: i + 1}, want)
	}

	// Without a time it is no entry, and neither is a line of it that has one.
	for _, line := range []string{"web srv 2026-01-09T12:00:00+0000 started", "    1  2026-01-09T12:00:00+0000 rm x"} {
		noTime := "   11  cat <<E\n" + line + "\nE\n"
		if _, err := db.AddFromPrompt(bufio.NewReader(strings.NewReader(noTime)), "user", "host", "42", "/", "0"); !errors.Is(err, ErrNoTimes) {
			t.Errorf("%q: wanted %v, got %v", noTime, ErrNoTimes, err)
		}
		if err := CheckTimes([]byte(noTime), true); !errors.Is(err, ErrNoTimes) {
			t.Errorf("%q: wanted %v, got %v", noTime, ErrNoTimes, err)
		}
	}
	expectQuery(t, db, "nothing else should be stored", conf.QueryParams{Type: conf.QUERY, Command: "%", Format: conf.FORMAT_ROWS}, "1,2,3")
}
