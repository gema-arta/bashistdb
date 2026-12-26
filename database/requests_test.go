package database

import (
	"path/filepath"
	"testing"
)

func TestFirstTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite3")
	for run, want := range []map[int64]bool{
		{1: true, -1: true, 1 << 62: true},
		{1: false, -1: false, 1 << 62: false, 2: true}, // After a restart
	} {
		db, err := NewWithPath(path)
		if err != nil {
			t.Fatal(err)
		}
		for id, first := range want {
			if got, err := db.FirstTime(id); err != nil || got != first {
				t.Errorf("run %d, request %d: wanted %v, got %v, %v", run, id, first, got, err)
			}
			if got, err := db.FirstTime(id); err != nil || got {
				t.Errorf("run %d, request %d: the second time should not be the first, got %v, %v", run, id, got, err)
			}
		}
		_ = db.Close()
	}
}
