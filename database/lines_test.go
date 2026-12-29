package database

import (
	"bufio"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// historyOf returns what the history command prints for these commands, which
// have the given numbers and ran one second after the other.
func historyOf(start time.Time, first int, commands ...string) string {
	var b strings.Builder
	for i, c := range commands {
		b.WriteString("  " + strconv.Itoa(first+i) + "  " + start.Add(time.Duration(i)*time.Second).Format(RFC3339alt) + " " + c + "\n")
	}
	return b.String()
}

var (
	morning = time.Date(2026, 1, 10, 8, 0, 0, 0, time.UTC)
	noon    = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
)

const (
	withExport  = "cat > log <<E\nweb srv 2026-01-09T12:00:00+0000 started\n\n% u h   2026-01-09T12:00:00+0000 ls\nE"
	withHistory = "echo '\n    3  2026-01-09T12:00:00+0000 rm x\n  700  2026-01-09T12:00:01+0000 rm y\n'"
)

// The history command numbers its entries one by one, which tells them from
// lines in a command that only look like entries.
func TestImportKeepsCommandsWhole(t *testing.T) {
	filtered := func(numbers ...int) (history string) {
		for _, n := range numbers {
			history += historyOf(noon.Add(time.Duration(n)*time.Minute), n, "ssh "+strconv.Itoa(n)+" <<E")
		}
		return history
	}
	for name, tt := range map[string]struct {
		in   string
		want []string // The commands by time
	}{
		"history": {historyOf(noon, 7, "ls", withExport, "make", withHistory, withExport, "exit"),
			[]string{"ls", withExport, "make", withHistory, withExport, "exit"}},
		"two files, the first ends within a here-document": {
			historyOf(morning, 1, "ls", "cat <<E") + historyOf(noon, 1, "one", "two", "three", "four"),
			[]string{"ls", "cat <<E", "one", "two", "three", "four"}},
		"two files, the second lacks some entries": {
			historyOf(morning, 1, "ls", "make") + historyOf(noon, 1, "one") + historyOf(noon.Add(time.Hour), 3, "three", "four"),
			[]string{"ls", "make", "one", "three", "four"}},
		"entries that grep let through": {filtered(3, 17, 18, 40), []string{"ssh 3 <<E", "ssh 17 <<E", "ssh 18 <<E", "ssh 40 <<E"}},
		"an export after a here-document": {
			historyOf(morning, 1, "cat <<E\nx\nE") + "web srv 2026-01-10T12:00:00+0000 started\n",
			[]string{"cat <<E\nx\nE", "started"}},
		"the next number is far away": {
			historyOf(morning, 1, "cat <<E") + "web srv 2026-01-10T12:00:00+0000 started\n" + strings.Repeat("x\n", 5000) + historyOf(noon.Add(time.Hour), 2, "ls"),
			[]string{"cat <<E", "started", "ls"}},
	} {
		t.Run(name, func(t *testing.T) {
			db, cleanup := newTestDB(t)
			defer cleanup()
			if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(tt.in)), "user", "host", "", "", ""); err != nil {
				t.Fatal(err)
			}
			if got := storedCommands(t, db); !slices.Equal(got, tt.want) {
				t.Errorf("wrong commands.\nWanted: %q\nGot   : %q", tt.want, got)
			}
		})
	}
}

func storedCommands(t *testing.T, db Database) (commands []string) {
	t.Helper()
	rows, err := db.Query(`SELECT command FROM history ORDER BY datetime, rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, c)
	}
	return commands
}

func TestSplit(t *testing.T) {
	list := func(first int, commands ...string) string { return historyOf(noon, first, commands...) }
	for name, tt := range map[string]struct {
		history    string
		fromPrompt bool
		rest       string
		commands   []string
	}{
		"nothing special":        {history: list(1, "ls", "cat <<E\nx\nE", "make"), rest: list(1, "ls", "cat <<E\nx\nE", "make")},
		"nothing":                {},
		"an empty line":          {history: "\n", rest: "\n"},
		"no newline at the end":  {history: list(1, "ls") + "x", rest: list(1, "ls") + "x"},
		"special ones":           {history: list(1, "ls") + list(2, withExport) + "\n" + list(3, withHistory) + list(4, "make"), rest: list(1, "ls") + list(4, "make"), commands: []string{list(2, withExport) + "\n", list(3, withHistory)}},
		"from the prompt":        {history: list(1, withExport), fromPrompt: true, commands: []string{list(1, withExport)}},
		"more from the prompt":   {history: list(1, "ls", withExport, "make"), fromPrompt: true, commands: []string{list(1, "ls", withExport, "make")}},
		"usual, from the prompt": {history: list(1, "ls"), fromPrompt: true, rest: list(1, "ls")},
	} {
		rest, commands, err := Split([]byte(tt.history), tt.fromPrompt)
		var got []string
		for _, c := range commands {
			got = append(got, string(c))
		}
		if err != nil || string(rest) != tt.rest || !slices.Equal(got, tt.commands) {
			t.Errorf("%s:\nWanted: %q and %q\nGot   : %q and %q, %v", name, tt.rest, tt.commands, rest, got, err)
		}
	}
	for name, history := range map[string]string{
		"no times":                        "    1  ls\n    2  make\n",
		"no time but a line that has one": "    1  cat <<E\nweb srv 2026-01-09T12:00:00+0000 started\nE\n",
	} {
		if _, _, err := Split([]byte(history), true); !errors.Is(err, ErrNoTimes) {
			t.Errorf("%s: wanted %v, got %v", name, ErrNoTimes, err)
		}
	}
}
