package database

import (
	"bufio"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

func loadHistory(t *testing.T, db Database, history string) {
	t.Helper()
	if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(history)), "user", "host", "", ""); err != nil {
		t.Fatal("AddFromBuffer failed:", err)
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
