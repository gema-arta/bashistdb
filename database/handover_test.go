package database

import (
	"errors"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

func TestHandOver(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	addHistory(t, db, "host", "  1  2026-01-10T12:00:02+0000 third\n  2  2026-01-10T15:00:00+0300 first\nof two lines\n  3  2026-01-10T12:00:01+0000 second\n")

	if n, err := db.HandOver(2, func([]byte) error { return errors.New("refused") }); err == nil || n != 0 {
		t.Errorf("a failed delivery should be reported, got %d, %v", n, err)
	}

	var got []string
	deliver := func(export []byte) error {
		got = append(got, string(export))
		if len(got) == 1 {
			// Meanwhile another process hands over the same entries and a third one adds a new
			// entry, which gets the row id of one that is gone.
			if _, err := db.Exec(`DELETE FROM history`); err != nil {
				t.Fatal(err)
			}
			addHistory(t, db, "host", "  1  2026-01-10T12:00:05+0000 new\n")
		}
		return nil
	}
	for _, want := range []int{2, 1, 0} {
		if n, err := db.HandOver(2, deliver); err != nil || n != want {
			t.Fatalf("wanted %d entries handed over, got %d, %v", want, n, err)
		}
	}

	want := "% user host   2026-01-10T15:00:00+0300 first%0Aof%20two%20lines\n" +
		"user host 0 . 2026-01-10T12:00:01+0000 second" + "|" +
		"user host 0 . 2026-01-10T12:00:05+0000 new"
	if s := strings.Join(got, "|"); s != want {
		t.Errorf("entries should be handed over once, oldest first.\nWanted: %s\nGot   : %s", want, s)
	}
	expectQuery(t, db, "nothing should be left", conf.QueryParams{Type: conf.QUERY, Command: "%%"}, "")
}
