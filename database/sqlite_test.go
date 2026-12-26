package database

import (
	"testing"

	"github.com/mattn/go-sqlite3"
)

// Each prompt starts a process that writes to the database. Before 3.51.3, SQLite
// could corrupt a database in WAL mode if two connections write or checkpoint at
// the same instant: https://sqlite.org/wal.html, "The WAL-Reset Bug".
func TestSQLiteHasTheWALResetFix(t *testing.T) {
	if version, number, _ := sqlite3.Version(); number < 3051003 {
		t.Errorf("SQLite should be 3.51.3 or later, got %s", version)
	}
}
