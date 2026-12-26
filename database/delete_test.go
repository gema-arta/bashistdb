package database

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
)

// People delete commands that hold a password. It should not stay in the file,
// nor in the write-ahead log, which a server keeps for as long as it runs.
func TestDeletedCommandsLeaveNoTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite3")
	db, err := NewWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	traces := func() (n int) {
		files, err := filepath.Glob(path + "*")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			n += bytes.Count(data, []byte("TOPSECRET42"))
		}
		return n
	}

	loadHistory(t, db, "  1  2026-01-10T12:00:00+0000 ls\n  2  2026-01-10T12:00:01+0000 mysql -pTOPSECRET42\n  3  2026-01-10T12:00:02+0000 pwd\n")
	if traces() == 0 {
		t.Fatal("the command should be in the files before it is deleted")
	}
	if _, err := db.RunQuery(conf.QueryParams{Type: conf.DELETE, Rows: []int{2}}); err != nil {
		t.Fatal(err)
	}
	if n := traces(); n != 0 {
		t.Errorf("a deleted command should be gone from the files, found it %d times", n)
	}
}

// Emptying the write-ahead log has to wait for those who read, for instance with
// a pager, and keeps others from writing all that time. They give up after busyTimeout.
func TestDeletingDoesNotHoldUpOthers(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	loadHistory(t, db, "  1  2026-01-10T12:00:00+0000 ls\n  2  2026-01-10T12:00:01+0000 pwd\n")
	del := func(row int) (string, time.Duration) {
		start := time.Now()
		out, err := db.RunQuery(conf.QueryParams{Type: conf.DELETE, Rows: []int{row}})
		if err != nil {
			t.Fatal(err)
		}
		return string(out), time.Since(start)
	}

	reader, err := db.Query(`SELECT command FROM history`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	if !reader.Next() {
		t.Fatal("there should be something to read")
	}
	out, took := del(1)
	if took > busyTimeout/2 {
		t.Errorf("it should not wait for as long as %v", took)
	}
	if !strings.HasPrefix(out, "Deleted 1 of 1 rows.") || !strings.Contains(out, "write-ahead log") {
		t.Errorf("it should tell that a trace is left, got %q", out)
	}

	_ = reader.Close()
	if out, _ := del(2); out != "Deleted 1 of 1 rows." {
		t.Errorf("there should be nothing more to tell without readers, got %q", out)
	}
}
