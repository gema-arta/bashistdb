package database

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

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
