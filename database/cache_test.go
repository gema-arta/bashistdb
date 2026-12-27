package database

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// cacheSize returns the page cache setting of the only connection of a database.
func cacheSize(t *testing.T, db Database) (size int) {
	t.Helper()
	if err := db.QueryRow(`PRAGMA cache_size`).Scan(&size); err != nil {
		t.Fatal(err)
	}
	return size
}

func TestImportCache(t *testing.T) {
	if importCache == 0 {
		t.Skip("this build imports with the default cache")
	}
	db, cleanup := newTestDB(t)
	defer cleanup()
	db.SetMaxOpenConns(1)

	for _, tt := range []struct {
		name         string
		before, want int
	}{
		{"the default is too small", -2000, -importCache},
		{"a larger one may stay", -2 * importCache, -2 * importCache},
		{"so may one that is given in pages", 5000, 5000},
	} {
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err := setCacheSize(conn, tt.before); err != nil {
			t.Fatal(err)
		}
		reset, err := useImportCache(conn)
		if err != nil {
			t.Fatal(err)
		}
		var during int
		if err := conn.QueryRowContext(context.Background(), `PRAGMA cache_size`).Scan(&during); err != nil {
			t.Fatal(err)
		}
		reset()
		_ = conn.Close()
		if during != tt.want {
			t.Errorf("%s: wanted %d during the import, got %d", tt.name, tt.want, during)
		}
		if after := cacheSize(t, db); after != tt.before {
			t.Errorf("%s: the connection should get back its %d, got %d", tt.name, tt.before, after)
		}
	}
}

// The server keeps its connections, so they must not keep the memory of an import.
func TestConnectionsDoNotKeepTheImportCache(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	db.SetMaxOpenConns(1)
	before := cacheSize(t, db)

	loadHistory(t, db, "  1  2026-01-10T12:00:00+0000 ls\n")
	if after := cacheSize(t, db); after != before {
		t.Errorf("the cache should be %d again after an import, got %d", before, after)
	}

	broken := io.MultiReader(strings.NewReader("  1  2026-01-10T12:00:01+0000 ls\n"), failingReader{})
	if _, err := db.AddFromBuffer(bufio.NewReader(broken), "user", "host", "", "", ""); err == nil {
		t.Error("an import that can not be read to its end should fail")
	}
	if after := cacheSize(t, db); after != before {
		t.Errorf("the cache should be %d again after a failed import, got %d", before, after)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }
