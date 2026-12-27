package database

import (
	"bufio"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

// exitCodes returns the exit codes in the database in the order the commands ran.
func exitCodes(t *testing.T, db Database) []string {
	t.Helper()
	rows, err := db.Query(`SELECT exitcode FROM history ORDER BY datetime, rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var codes []string
	for rows.Next() {
		var code sql.NullInt64
		if err := rows.Scan(&code); err != nil {
			t.Fatal(err)
		}
		if code.Valid {
			codes = append(codes, fmt.Sprint(code.Int64))
		} else {
			codes = append(codes, "unknown")
		}
	}
	return codes
}

func TestExitCodeIsStored(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	for i, code := range []string{"0", "1", "255", "", "256", "-1", "x"} {
		history := fmt.Sprintf("  1  2026-01-10T12:00:%02d+0000 make\n", i)
		if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(history)), "user", "host", "42", "/", code); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"0", "1", "255", "unknown", "unknown", "unknown", "unknown"}
	if got := exitCodes(t, db); !slices.Equal(got, want) {
		t.Errorf("wanted %s, got %s", want, got)
	}
}

const schema3 = `
CREATE TABLE history (user TEXT, host TEXT, command TEXT, datetime DATETIME,
    shellpid TEXT DEFAULT '', workdir TEXT DEFAULT '', utcoffset INTEGER DEFAULT 0, PRIMARY KEY (user, host, command, datetime));
CREATE INDEX HistoryDatetimeIdx ON history(datetime);
CREATE TABLE admin (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE connlog (datetime TEXT PRIMARY KEY, remote TEXT);
CREATE TABLE rlookup (ip TEXT PRIMARY KEY, reverse TEXT);
CREATE VIEW connections AS SELECT datetime, remote, reverse FROM connlog AS c LEFT JOIN rlookup AS r ON c.remote=r.ip;
INSERT INTO admin VALUES ('version', '3');
INSERT INTO history(rowid, user, host, command, datetime, shellpid, workdir, utcoffset) VALUES
    (3, 'user', 'host', 'make', '2026-01-10 12:00:00+00:00', '42', '/src', 10800);
`

// Version 3 closed the database to others and chose the journal. If either is
// different now, somebody wants it that way.
func TestUpgradeFrom3ChangesNothingElse(t *testing.T) {
	path := oldDatabase(t, schema3)
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	db, err := NewWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	expectQuery(t, db, "the history should be there", conf.QueryParams{Type: conf.QUERY, Command: "%%", Format: conf.FORMAT_LOG},
		"2026-01-10T15:00:00+0300 user@host [/src] make")
	if got := exitCodes(t, db); !slices.Equal(got, []string{"unknown"}) {
		t.Errorf("the exit code of an old command is not known, got %s", got)
	}
	if got := journalMode(t, db); got != "delete" {
		t.Errorf("the journal should stay as it is, got %s", got)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0640 {
		t.Errorf("%s should stay as its owner shares it, got %v, %v", filepath.Base(path), info.Mode(), err)
	}
}
