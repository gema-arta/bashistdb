package database

import (
	"net"
	"testing"
)

// Each command of each client is a connection, so the log needs an end.
func TestConnectionLogHasALimit(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const extra = 1500 // From before there was a limit
	if _, err := db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO connlog SELECT printf('2020-01-01 %06d', i), '192.0.2.1' FROM n;
		INSERT INTO rlookup VALUES ('127.0.0.1', 'localhost')`, maxConnections+extra); err != nil {
		t.Fatal(err)
	}
	logged := func() (n int, oldest string) {
		if err := db.QueryRow(`SELECT count(*), min(datetime) FROM connlog`).Scan(&n, &oldest); err != nil {
			t.Fatal(err)
		}
		return n, oldest
	}

	wants := []int{maxConnections + extra + 1 - maxCleanup, maxConnections, maxConnections}
	for i, want := range wants {
		if err := db.LogConn(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 25625}); err != nil {
			t.Fatal(err)
		}
		if n, _ := logged(); n != want {
			t.Errorf("after connection %d the log should hold %d of them, got %d", i+1, want, n)
		}
	}
	if _, oldest := logged(); oldest != "2020-01-01 001504" {
		t.Errorf("the oldest connections should go first, but the oldest left is %s", oldest)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM connlog WHERE remote = '127.0.0.1'`).Scan(&n); err != nil || n != len(wants) {
		t.Errorf("new connections should be in the log, wanted %d, got %d, %v", len(wants), n, err)
	}
}
