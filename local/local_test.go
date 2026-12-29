package local

import (
	"bufio"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/database"
)

// setDB makes a database with the given history the one to run on.
func setDB(t *testing.T, history string) {
	t.Helper()
	conf.Database = filepath.Join(t.TempDir(), "test.sqlite3")
	db, err := database.New()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.AddFromBuffer(bufio.NewReader(strings.NewReader(history)), "user", "host", "", "", ""); err != nil {
		t.Fatal(err)
	}
}

// query runs a query with stdout set to the given file.
func query(t *testing.T, stdout *os.File, qp conf.QueryParams) error {
	t.Helper()
	old := os.Stdout
	os.Stdout = stdout
	defer func() { os.Stdout = old }()
	conf.Operation, conf.QParams = conf.OP_QUERY, qp
	return Run()
}

func printed(t *testing.T, qp conf.QueryParams) (string, error) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	queryErr := query(t, f, qp)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), queryErr
}

var all = conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_COMMAND_LINE}

func TestQueryPrintsItsResult(t *testing.T) {
	setDB(t, "  1  2026-01-10T12:00:00+0000 make\n  2  2026-01-10T12:00:01+0000 make test\n")
	nothing := all
	nothing.Command = "%nothing%"
	for name, tt := range map[string]struct {
		qp   conf.QueryParams
		want string
	}{
		"two commands": {all, "1 make\n2 make test\n"},
		"no command":   {nothing, "\n"},
	} {
		if out, err := printed(t, tt.qp); err != nil || out != tt.want {
			t.Errorf("%s: wanted %q, got %q, %v", name, tt.want, out, err)
		}
	}
}

func TestFailedQueryPrintsNothing(t *testing.T) {
	setDB(t, "  1  2026-01-10T12:00:00+0000 make\n")
	out, err := printed(t, conf.QueryParams{Type: conf.QUERY_ROW, Kappa: 99})
	if err == nil || out != "" {
		t.Errorf("a query that fails should return its error and print nothing, got %v and %q", err, out)
	}
}

// Someone who exports the history to a full disk should not believe in that copy.
func TestQueryFailsIfItsResultCanNotBeWritten(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("needs /dev/full")
	}
	defer func() { _ = full.Close() }()
	setDB(t, "  1  2026-01-10T12:00:00+0000 make\n")
	if err := query(t, full, all); err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Errorf("a result that can not be written should be an error, got: %v", err)
	}
}

func TestHintIfOptionsFollowTheQuery(t *testing.T) {
	setDB(t, "  1  2026-01-10T12:00:00+0000 git status\n")
	args, option := os.Args, conf.OptionInQuery
	defer func() { os.Args, conf.OptionInQuery = args, option }()
	conf.OptionInQuery = "-f"
	var log strings.Builder
	conf.Log.SetOutput(&log)
	defer conf.Log.SetOutput(os.Stderr)

	if _, err := printed(t, all); err != nil || log.Len() != 0 {
		t.Errorf("a query that finds something needs no hint, got %q, %v", log.String(), err)
	}
	nothing := all
	nothing.Command = "%git -f json%"
	if _, err := printed(t, nothing); err != nil || !strings.Contains(log.String(), "-f") {
		t.Errorf("there should be a hint about -f, got %q, %v", log.String(), err)
	}
}

// The prompt hands over what it knows about the command in the environment. The
// first prompt of a terminal knows nothing: the command is of another terminal.
func TestImportTakesWhatThePromptKnows(t *testing.T) {
	// The rest of a command may look like the output of history or of our export.
	const command = "cat <<E\nweb srv 2026-01-09T12:00:00+0000 started\n  7  2026-01-09T12:00:00+0000 rm x\nE"
	for _, tt := range []struct{ pid, cwd, exit, want string }{
		{"42", "/src", "2", "%2 user host 42 %2Fsrc 2026-01-10T12:00:00+0000 "},
		{"", "", "", "% user host   2026-01-10T12:00:00+0000 "},
	} {
		setDB(t, "")
		path := filepath.Join(t.TempDir(), "stdin")
		if err := os.WriteFile(path, []byte("  1  2026-01-10T12:00:00+0000 "+command+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("BASHISTDB_PID", tt.pid)
		t.Setenv("BASHISTDB_CWD", tt.cwd)
		t.Setenv("BASHISTDB_EXIT", tt.exit)
		conf.Operation, conf.User, conf.Hostname = conf.OP_IMPORT, "user", "host"
		stdin := os.Stdin
		os.Stdin = f
		err = Run()
		os.Stdin = stdin
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		export := all
		export.Format = conf.FORMAT_EXPORT
		want := tt.want + url.PathEscape(command) + "\n"
		if out, err := printed(t, export); err != nil || out != want {
			t.Errorf("the entry should be whole and have what the prompt knows.\nWanted: %q\nGot   : %q, %v", want, out, err)
		}
	}
}
