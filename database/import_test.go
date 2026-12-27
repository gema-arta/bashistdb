package database

import (
	"bufio"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// While one shell imports a long history, the others keep sending commands.
// A command that can not be written before the busy timeout ends is lost.
func TestLongImportLetsOthersWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite3")
	var dbs [2]Database
	for i := range dbs {
		var err error
		if dbs[i], err = NewWithPath(path); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = dbs[i].Close() }()
	}
	add := func(db Database, r io.Reader) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := db.AddFromBuffer(bufio.NewReader(r), "user", "host", "", "", "")
			done <- err
		}()
		return done
	}

	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	imported := add(dbs[0], r)
	entries := 0
	feed := func() {
		entries++
		if _, err := fmt.Fprintf(w, "  %d  2026-01-10T12:00:00+0000 import %d\n", entries, entries); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		feed() // By the time the third one is read, the first one is written.
	}

	prompt := add(dbs[1], strings.NewReader("  1  2026-01-10T12:00:00+0000 prompt\n"))
	for waiting := true; waiting; {
		select {
		case err := <-prompt:
			if err != nil {
				t.Errorf("a command should not have to wait for the end of an import, got: %v", err)
			}
			waiting = false
		case <-time.After(10 * time.Millisecond):
			feed()
		}
	}
	_ = w.Close()
	if err := <-imported; err != nil {
		t.Fatal(err)
	}

	var n int
	if err := dbs[0].QueryRow(`SELECT count(*) FROM history`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != entries+1 {
		t.Errorf("wanted the %d entries of the import and the command, got %d", entries, n)
	}
}

// Appending line by line would copy the whole command for each of its lines, so
// that the cost would grow with the square of their number.
func TestCostOfManyLinesGrowsWithTheirNumber(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	allocated := func(lines int) uint64 {
		command := fmt.Sprintf("cat <<EOF > %d%s\n\nEOF", lines, strings.Repeat("\nline of a long here document", lines))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		loadHistory(t, db, "  1  2026-01-10T12:00:00+0000 "+command+"\n")
		runtime.ReadMemStats(&after)

		var n int
		if err := db.QueryRow(`SELECT count(*) FROM history WHERE command = ?`, command).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("the command of %d lines should be stored as it was", lines)
		}
		return after.TotalAlloc - before.TotalAlloc
	}

	few, many := allocated(2500), allocated(10000)
	if growth := float64(many) / float64(few); growth > 8 {
		t.Errorf("4 times the lines should take about 4 times the memory, got %.1f times: %d and %d KiB", growth, few>>10, many>>10)
	} else {
		t.Logf("4 times the lines take %.1f times the memory: %d and %d KiB", growth, few>>10, many>>10)
	}
}
