package database

import (
	"bufio"
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
)

// Exporting a history and importing it elsewhere should give the same history.
func TestExportRoundTrip(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	at := time.Date(2026, 1, 10, 12, 0, 0, 0, time.FixedZone("", 3*60*60))
	records := []struct{ user, host, command, shellpid, workdir, exitcode string }{
		{"user", "host", "ls", "", "", ""},
		{"user", "host", "ls -l", "42", "/src", "0"},
		{"user", "host", "make 100%\nmake install", "", "", "2"},
		{"user", "host", "ls %41 100%", "42", "/home/user/my files/100%", ""},
		{"user", "host", "for i in 1 2\ndo echo $i\n\ndone", "42", "/src", "130"},
		{"user", "host", "cat <<EOF\nalice host1 1 . 2026-01-10T12:00:00+0000 not an entry\nEOF", "", "", ""},
		{"user", "host", "ends with a newline\n", "", "", ""},
		{"john.doe", "host", "ls", "", "", "1"},
		{"DOMAIN\\John Doe", "my host", "echo привет", "42", "/tmp/новая папка", "255"},
		{"γιώργος", "host", "echo γεια σου κόσμε", "42", "/tmp/νέος φάκελος", ""},
		{"გიორგი", "ჩემი კომპიუტერი", "echo გამარჯობა მსოფლიო", "42", "/tmp/ახალი საქაღალდე", "0"},
		{"Արամ", "host", "echo բարև\necho աշխարհ", "42", "/tmp/նոր թղթապանակ", "1"},
		{"%", "%41", "ls", "", "", ""},
	}
	for i, r := range records {
		addRecord(t, db, r.user, r.host, r.command, at.Add(time.Duration(i)*time.Second), r.shellpid, r.workdir, r.exitcode)
	}
	all := conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%"}

	all.Format = conf.FORMAT_EXPORT
	export, err := db.RunQuery(all)
	if err != nil {
		t.Fatal(err)
	}
	other, cleanupOther := newTestDB(t)
	defer cleanupOther()
	stats, err := other.AddFromBuffer(bufio.NewReader(bytes.NewReader(export)), "importer", "elsewhere", "7", "/", "9")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Processed 13 entries, successful 13, failed 0."; stats != want {
		t.Errorf("wanted %q, got %q for:\n%s", want, stats, export)
	}

	all.Format = conf.FORMAT_JSON
	want, err := db.RunQuery(all)
	if err != nil {
		t.Fatal(err)
	}
	got, err := other.RunQuery(all)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the imported history differs.\nWanted: %s\nGot   : %s\nExport: %s", want, got, export)
	}
	if want, got := exitCodes(t, db), exitCodes(t, other); !slices.Equal(got, want) {
		t.Errorf("the imported exit codes differ.\nWanted: %s\nGot   : %s\nExport: %s", want, got, export)
	}
}

func TestImportExportsOfOlderVersions(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const export = `user1 host1 2026-01-10T12:00:00+0000 four fields
john.doe host1 2026-01-10T12:00:01+0000 four fields, dot
user1 host1 0 . 2026-01-10T12:00:02+0000 no pid and workdir
john.doe host1 42 %2Fsrc%2Fmy%20app 2026-01-10T12:00:03+0000 six fields, dot
`
	stats, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(export)), "importer", "elsewhere", "7", "/", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Processed 4 entries, successful 4, failed 0."; stats != want {
		t.Errorf("wanted %q, got %q", want, stats)
	}
	expectQuery(t, db, "exports of older versions should still import",
		conf.QueryParams{Type: conf.QUERY, Command: "%%", Format: conf.FORMAT_LOG},
		`2026-01-10T12:00:00+0000 user1@host1 [] four fields
2026-01-10T12:00:01+0000 john.doe@host1 [] four fields, dot
2026-01-10T12:00:02+0000 user1@host1 [] no pid and workdir
2026-01-10T12:00:03+0000 john.doe@host1 [/src/my app] six fields, dot`)
}

func TestDamagedEscapedEntryIsSkipped(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const export = "% user host   2026-01-10T12:00:00+0000 bad%ZZ\n% user host   2026-01-10T12:00:01+0000 good%0Aone\n"
	stats, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(export)), "importer", "elsewhere", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Processed 2 entries, successful 1, failed 1."; stats != want {
		t.Errorf("wanted %q, got %q", want, stats)
	}
}

// What merely looks like a datetime is part of a command, no reason to give up.
func TestLinesThatResembleEntries(t *testing.T) {
	db, cleanup := newTestDB(t)
	defer cleanup()
	const command = "cat <<EOF\necho title ------------------------ end\n1 2026-99-99T12:00:00+0000 x\nEOF"
	stats := addHistory(t, db, "host", "  1  2026-01-10T12:00:00+0000 "+command+"\n  2  2026-01-10T12:00:01+0000 ls\n")
	if want := "Processed 2 entries, successful 2, failed 0."; stats != want {
		t.Errorf("wanted %q, got %q", want, stats)
	}
	expectQuery(t, db, "the command should be stored whole",
		conf.QueryParams{Type: conf.QUERY_ROW, Kappa: 1}, command)
}
