package network

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
	"github.com/andmarios/bashistdb/database"
)

// setServerDB gives the server a database and the shared key of the protocol.
func setServerDB(t *testing.T) {
	t.Helper()
	var err error
	db, err = database.NewWithPath(filepath.Join(t.TempDir(), "test.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conf.Key = []byte("test-key")
}

// startServer runs the accept loop on a loopback listener; clients reach it
// through conf.Address.
func startServer(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	conf.Address = l.Addr().String()
	go func() { _ = serve(l) }()
}

// loggedConnections returns the number of connections recorded in the database.
func loggedConnections(t *testing.T) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM connlog`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// expectLoggedConnections waits for the server to log its connections, which it
// may do after it replies.
func expectLoggedConnections(t *testing.T, want int) {
	t.Helper()
	n := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if n = loggedConnections(t); n == want {
			return
		}
	}
	t.Errorf("connections that proved to hold the key should be logged, wanted %d, got %d", want, n)
}

// clientStdout runs ClientMode with os.Stdout replaced by a pipe and returns
// what it printed along with its error.
func clientStdout(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	err = f()
	_ = w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	return string(out), err
}

func TestClientReportsServerError(t *testing.T) {
	setServerDB(t)
	startServer(t)
	conf.Operation = conf.OP_QUERY
	// Asking for a row that doesn't exist makes the server's query fail.
	conf.QParams = conf.QueryParams{Type: conf.QUERY_ROW, Kappa: 99999, User: "%", Host: "%", Command: "%%"}

	out, err := clientStdout(t, ClientMode)

	const want = "sql: no rows in result set"
	if err == nil || err.Error() != want {
		t.Errorf("client should fail with the server's error %q, got: %v", want, err)
	}
	if out != "" {
		t.Errorf("a failed query should print nothing to stdout, got: %q", out)
	}
}

func TestClientPrintsServerResult(t *testing.T) {
	setServerDB(t)
	history := bufio.NewReader(bytes.NewReader([]byte("  1  2015-10-12T12:00:00+0000 ls\n")))
	if _, err := db.AddFromBuffer(history, "user", "host", "", "", ""); err != nil {
		t.Fatal(err)
	}
	startServer(t)
	conf.Operation = conf.OP_QUERY
	conf.QParams = conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 5, User: "user", Host: "host", Command: "%%", Format: conf.FORMAT_COMMAND_LINE}

	out, err := clientStdout(t, ClientMode)
	if err != nil {
		t.Fatalf("client should succeed, got: %v", err)
	}
	if out != "1 ls\n" {
		t.Errorf("client should print the server's result.\nWanted: %q\nGot   : %q", "1 ls\n", out)
	}
	expectLoggedConnections(t, 1)
}

func TestUnauthenticatedConnectionsAreNotLogged(t *testing.T) {
	setServerDB(t)
	startServer(t)

	// Anyone can open a connection; it must not cost a database write or a name lookup.
	for i := 0; i < 3; i++ {
		conn, err := net.Dial("tcp", conf.Address)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("not a bashistdb message\n")); err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	time.Sleep(200 * time.Millisecond)

	if n := loggedConnections(t); n != 0 {
		t.Errorf("connections that fail authentication should not be logged, got %d", n)
	}
}

// failingListener fails a fixed number of times before reporting a closed
// listener. It panics if the accept loop keeps hammering it.
type failingListener struct {
	calls, failures int
}

func (l *failingListener) Accept() (net.Conn, error) {
	l.calls++
	if l.calls > l.failures+50 {
		panic("accept loop did not back off")
	}
	if l.calls <= l.failures {
		return nil, errors.New("accept tcp [::]:25625: accept4: too many open files")
	}
	return nil, net.ErrClosed
}
func (l *failingListener) Close() error   { return nil }
func (l *failingListener) Addr() net.Addr { return nil }

func TestServeBacksOffOnAcceptErrors(t *testing.T) {
	start := time.Now()

	err := serve(&failingListener{failures: 3})

	if !errors.Is(err, net.ErrClosed) {
		t.Errorf("serve should stop once the listener is closed, got: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 3*100*time.Millisecond {
		t.Errorf("serve should pause between failed accepts; 3 failures took %v", elapsed)
	}
}

// connect opens a connection to the test server, sends it some bytes and
// leaves it open until the test ends.
func connect(t *testing.T, send []byte) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", conf.Address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.Write(send); err != nil {
		t.Fatal(err)
	}
	return conn
}

func lastCommands() conf.QueryParams {
	return conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 5, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_COMMAND_LINE}
}

func TestIdleConnectionsDoNotBlockClients(t *testing.T) {
	setServerDB(t)
	startServer(t)
	for i := 0; i < maxConcurrentConns+10; i++ {
		connect(t, nil)
	}
	time.Sleep(100 * time.Millisecond) // Let the server accept them all.

	conf.Operation = conf.OP_QUERY
	conf.QParams = lastCommands()
	if _, err := clientStdout(t, ClientMode); err != nil {
		t.Errorf("connections that send nothing should not keep a client out, got: %v", err)
	}
}

func TestAnnouncedSizeTakesNoMemory(t *testing.T) {
	setServerDB(t)
	startServer(t)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	// The start of a gob message of 9 MiB: the number of bytes of its length, negated, and the length.
	for i := 0; i < 10; i++ {
		connect(t, []byte{0xfd, 0x90, 0x00, 0x00})
	}
	time.Sleep(300 * time.Millisecond)

	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 5<<20 {
		t.Errorf("the server should allocate memory for what it receives, not for what is announced; it took %d MiB", got>>20)
	}
}

// importHistory runs the client as the prompt does: with a line of history as stdin.
func importHistory(t *testing.T, history, workdir string) error {
	t.Helper()
	return importFromShell(t, "42", history, workdir)
}

// importFromShell is importHistory for a prompt that tells this shell.
func importFromShell(t *testing.T, shellpid, history, workdir string) error {
	t.Helper()
	t.Setenv("BASHISTDB_PID", shellpid)
	t.Setenv("BASHISTDB_CWD", workdir)
	return importStdin(t, history)
}

// importByHand runs the client as people do: history | bashistdb
func importByHand(t *testing.T, history string) error {
	t.Helper()
	for _, name := range []string{"BASHISTDB_PID", "BASHISTDB_CWD", "BASHISTDB_EXIT"} {
		t.Setenv(name, "") // It brings back the old value in the end.
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	return importStdin(t, history)
}

func importStdin(t *testing.T, history string) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(history), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	stdin := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = stdin; _ = f.Close() }()
	conf.User, conf.Hostname, conf.Operation = "user", "host", conf.OP_IMPORT
	return ClientMode()
}

func TestCommandsSurviveAnOutage(t *testing.T) {
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	l, err := net.Listen("tcp", "127.0.0.1:0") // An address where nothing listens any more.
	if err != nil {
		t.Fatal(err)
	}
	conf.Address = l.Addr().String()
	_ = l.Close()

	for i, history := range []string{
		"  1  2026-01-10T12:00:00+0000 for i in 1 2\ndo echo $i; done\n",
		"  2  2026-01-10T12:00:01+0000 ls\n",
	} {
		if err := importHistory(t, history, "/down"); err == nil || !strings.Contains(err.Error(), conf.Outbox) {
			t.Errorf("import %d should fail and tell where the command is kept, got: %v", i, err)
		}
	}

	startServer(t)
	if err := importHistory(t, "  3  2026-01-10T12:00:02+0000 back\n", "/up"); err != nil {
		t.Fatal(err)
	}

	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_LOG})
	if err != nil {
		t.Fatal(err)
	}
	const want = "2026-01-10T12:00:00+0000 user@host [/down] for i in 1 2\ndo echo $i; done\n" +
		"2026-01-10T12:00:01+0000 user@host [/down] ls\n" +
		"2026-01-10T12:00:02+0000 user@host [/up] back"
	if string(got) != want {
		t.Errorf("commands of the outage should arrive with the next one.\nWanted: %s\nGot   : %s", want, got)
	}

	outbox, err := database.NewWithPath(conf.Outbox)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = outbox.Close() }()
	if n, err := outbox.HandOver(10, func([]byte) error { return nil }); n != 0 || err != nil {
		t.Errorf("delivered commands should not be kept any longer, got %d, %v", n, err)
	}
}

func TestNoOutboxWithoutAnOutage(t *testing.T) {
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	startServer(t)
	if err := importHistory(t, "  1  2026-01-10T12:00:00+0000 ls\n", "/"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(conf.Outbox); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a delivered command needs no outbox, got: %v", err)
	}
}

// A query only reads, so it has no reason to wait while an import writes.
func TestQueryDoesNotWaitForWriters(t *testing.T) {
	setServerDB(t)
	startServer(t)
	conf.Operation = conf.OP_QUERY
	conf.QParams = conf.QueryParams{Type: conf.QUERY_LASTK, Kappa: 5, User: "%", Host: "%", Command: "%%"}
	query := func() time.Duration {
		start := time.Now()
		if _, err := clientStdout(t, ClientMode); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	idle := query()

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO rlookup VALUES ('192.0.2.1', 'writer')`); err != nil {
		t.Fatal(err)
	}
	if busy := query(); busy > idle+2*time.Second {
		t.Errorf("a query took %v while the database was being written, and %v otherwise", busy, idle)
	}
	_ = tx.Rollback()
	expectLoggedConnections(t, 2)
}

func TestClientFailsIfItsResultCanNotBeWritten(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("needs /dev/full")
	}
	defer func() { _ = full.Close() }()
	setServerDB(t)
	startServer(t)
	conf.Operation, conf.QParams = conf.OP_QUERY, usersQuery.QParams
	stdout := os.Stdout
	os.Stdout = full
	defer func() { os.Stdout = stdout }()
	if err := ClientMode(); err == nil || !strings.Contains(err.Error(), "no space left") {
		t.Errorf("a result that can not be written should be an error, got: %v", err)
	}
}

// A server says nothing to those who do not hold its key, so the client has to tell.
func TestClientNamesAWrongPassphrase(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	conf.Address = l.Addr().String()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		_, _ = receive(context.Background(), conn, func(context.Context, []byte) (Message, error) {
			return Message{}, errors.New("could not decrypt message")
		})
		_ = conn.Close()
	}()
	if _, err := exchange(Message{Type: QUERY}); err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Errorf("the error should mention the passphrase, got: %v", err)
	}
}

// The prompt hides the errors of its imports, so queries tell if commands pile up.
func TestQueryTellsAboutCommandsThatWait(t *testing.T) {
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	l, err := net.Listen("tcp", "127.0.0.1:0") // An address where nothing listens any more.
	if err != nil {
		t.Fatal(err)
	}
	conf.Address = l.Addr().String()
	_ = l.Close()

	var log strings.Builder
	conf.Log.SetOutput(&log)
	defer conf.Log.SetOutput(os.Stderr)
	query := func() (string, error) {
		log.Reset()
		conf.Operation, conf.QParams = conf.OP_QUERY, usersQuery.QParams
		_, err := clientStdout(t, ClientMode)
		return log.String(), err
	}

	if got, _ := query(); got != "" {
		t.Errorf("nothing waits yet, got %q", got)
	}
	if err := importHistory(t, "  1  2026-01-10T12:00:00+0000 ls\n  2  2026-01-10T12:00:01+0000 pwd\n", "/"); err == nil {
		t.Fatal("the import should fail without a server")
	}
	if got, err := query(); err == nil || !strings.Contains(got, "2 commands") || !strings.Contains(got, conf.Outbox) {
		t.Errorf("a query that fails should tell about 2 commands in %s, got %q, %v", conf.Outbox, got, err)
	}
	startServer(t)
	if got, err := query(); err != nil || !strings.Contains(got, "2 commands") {
		t.Errorf("a query that succeeds should tell about 2 commands, got %q, %v", got, err)
	}
	if err := importHistory(t, "  3  2026-01-10T12:00:02+0000 id\n", "/"); err != nil {
		t.Fatal(err)
	}
	if got, err := query(); err != nil || got != "" {
		t.Errorf("nothing waits any longer, got %q, %v", got, err)
	}
}

func TestClientRefusesHistoryWithoutTimes(t *testing.T) {
	setServerDB(t)
	startServer(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	const history = "    1  ls\n    2  make\n"
	if err := importHistory(t, history, "/"); !errors.Is(err, database.ErrNoTimes) {
		t.Errorf("the import should fail for the lack of times, got %v", err)
	}
	if _, err := os.Stat(conf.Outbox); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("there is nothing to keep for later, got %v", err)
	}
	// An older client sends it, and would send it again and again if that was an error.
	if _, err := exchange(Message{Type: HISTORY, Payload: []byte(history), User: "user", Hostname: "host"}); err != nil {
		t.Errorf("the server should reply to it as before, got %v", err)
	}
}

// startOlderServer takes the place of a server that can not read all that the
// client exports. If it is not that old, it uses the keys that come with requests.
// It returns the history that this server got so far.
func startOlderServer(t *testing.T, usesKeys bool) (imports func() []string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	conf.Address = l.Addr().String()
	var mu sync.Mutex
	var got []string
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			if msg, err := receive(context.Background(), conn, decrypt); err == nil {
				if msg.Type == HISTORY {
					mu.Lock()
					got = append(got, string(msg.Payload))
					mu.Unlock()
				}
				if !usesKeys {
					msg.ReplyKey = nil
				}
				if reply, err := encryptReply(Message{Type: RESULT, Payload: []byte("done")}, msg.ReplyKey); err == nil {
					_ = dispatch(conn, reply)
				}
			}
			_ = conn.Close()
		}
	}()
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// An older server skips the entries that it can not read and says nothing about it.
func TestKeptCommandsWaitForTheUpgradeOfTheServer(t *testing.T) {
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	l, err := net.Listen("tcp", "127.0.0.1:0") // An address where nothing listens any more.
	if err != nil {
		t.Fatal(err)
	}
	conf.Address = l.Addr().String()
	_ = l.Close()
	if err := importHistory(t, "  1  2026-01-10T12:00:00+0000 for i in 1 2\ndo echo $i; done\n", "/down"); err == nil {
		t.Fatal("the import should fail without a server")
	}

	const direct = "  2  2026-01-10T12:00:01+0000 ls\n"
	var log strings.Builder
	conf.Log.SetOutput(&log)
	defer conf.Log.SetOutput(os.Stderr)
	for _, usesKeys := range []bool{false, true} {
		imports := startOlderServer(t, usesKeys)
		if err := importHistory(t, direct, "/old"); err != nil {
			t.Fatal(err)
		}
		if got := imports(); !slices.Equal(got, []string{direct}) {
			t.Errorf("an older server should get new commands only, got %q", got)
		}
		log.Reset()
		conf.Operation, conf.QParams = conf.OP_QUERY, usersQuery.QParams
		if _, err := clientStdout(t, ClientMode); err != nil {
			t.Fatal(err)
		}
		if got := log.String(); !strings.Contains(got, "1 commands") || !strings.Contains(got, "until you upgrade the server") {
			t.Errorf("a query should tell what the command waits for, got %q", got)
		}
	}

	startServer(t)
	if err := importHistory(t, "  3  2026-01-10T12:00:02+0000 back\n", "/up"); err != nil {
		t.Fatal(err)
	}
	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_LOG})
	if err != nil {
		t.Fatal(err)
	}
	const want = "2026-01-10T12:00:00+0000 user@host [/down] for i in 1 2\ndo echo $i; done\n" +
		"2026-01-10T12:00:02+0000 user@host [/up] back"
	if string(got) != want {
		t.Errorf("the command should arrive after the upgrade.\nWanted: %s\nGot   : %s", want, got)
	}
}

// It has to survive an outage as well.
func TestExitCodeReachesTheServer(t *testing.T) {
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	l, err := net.Listen("tcp", "127.0.0.1:0") // An address where nothing listens any more.
	if err != nil {
		t.Fatal(err)
	}
	conf.Address = l.Addr().String()
	_ = l.Close()
	t.Setenv("BASHISTDB_EXIT", "130")
	if err := importHistory(t, "  1  2026-01-10T12:00:00+0000 make\n", "/"); err == nil {
		t.Fatal("the import should fail without a server")
	}
	startServer(t)
	t.Setenv("BASHISTDB_EXIT", "0")
	if err := importHistory(t, "  2  2026-01-10T12:00:01+0000 ls\n", "/"); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT group_concat(command || ' ' || coalesce(exitcode, 'unknown'), ', ' ORDER BY datetime) FROM history`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "make 130, ls 0"; got != want {
		t.Errorf("wanted %q, got %q", want, got)
	}
}

// A line of a command that the prompt sends is no entry, whatever it looks like.
func TestCommandOfThePromptStaysWhole(t *testing.T) {
	const command = "cat <<E\nweb srv 2026-01-09T12:00:00+0000 started\n  7  2026-01-09T12:00:00+0000 rm x\nE"
	history := func(second int) string {
		return "  1  2026-01-10T12:00:0" + strconv.Itoa(second) + "+0000 " + command + "\n"
	}
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	l, err := net.Listen("tcp", "127.0.0.1:0") // An address where nothing listens any more.
	if err != nil {
		t.Fatal(err)
	}
	conf.Address = l.Addr().String()
	_ = l.Close()
	if err := importHistory(t, history(0), "/"); err == nil {
		t.Fatal("the import should fail without a server")
	}
	startServer(t)
	if err := importHistory(t, history(1), "/"); err != nil {
		t.Fatal(err)
	}
	// Older clients tell only the shell.
	if _, err := exchange(Message{Type: HISTORY, Payload: []byte(history(2)), User: "user", Hostname: "host", ShellPID: "42"}); err != nil {
		t.Fatal(err)
	}
	// The first prompt of a terminal does not know the shell of the command that it sends.
	if err := importFromShell(t, "", history(3), ""); err != nil {
		t.Fatal(err)
	}

	rows, err := db.Query(`SELECT user || '@' || host || ' ' || command FROM history ORDER BY datetime`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if want := slices.Repeat([]string{"user@host " + command}, 4); !slices.Equal(got, want) {
		t.Errorf("the outbox, the client, an older one and a new terminal should each give a whole command, got %q", got)
	}
}

// Servers from before AddFromPrompt cut a command at a line that looks like an
// entry. So such commands go in the export format, as soon as the server reads it.
func TestOlderServersDoNotCutCommands(t *testing.T) {
	const (
		plain = "  1  2026-01-10T12:00:00+0000 ls\n"
		whole = "  2  2026-01-10T12:00:01+0000 cat <<E\nweb srv 2026-01-09T12:00:00+0000 started\nE\n"
		last  = "  3  2026-01-10T12:00:02+0000 make\n"
		also  = "  4  2026-01-10T12:00:03+0000 echo '\n  1  2026-01-10T12:00:00+0000 rm x\n'\n"
		exit  = "  5  2026-01-10T12:00:04+0000 exit\n"
	)
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	imports := startOlderServer(t, true)
	if err := importHistory(t, whole, "/src"); err != nil {
		t.Fatal(err)
	}
	if err := importByHand(t, plain+whole+last+also+exit); err != nil {
		t.Fatal(err)
	}
	if err := importHistory(t, plain, "/src"); err != nil {
		t.Fatal(err)
	}
	// Such a prompt sends the latest three commands. Without the one in the
	// middle, the numbers would not tell any more what belongs together.
	if err := importHistory(t, plain+whole+last, "/src"); err != nil {
		t.Fatal(err)
	}
	if got, want := imports(), []string{"", plain + last + exit, plain, ""}; !slices.Equal(got, want) {
		t.Errorf("an older server should get only what it understands.\nWanted: %q\nGot   : %q", want, got)
	}

	startServer(t)
	if err := importHistory(t, "  6  2026-01-10T12:00:05+0000 back\n", "/up"); err != nil {
		t.Fatal(err)
	}
	got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%", Format: conf.FORMAT_LOG})
	if err != nil {
		t.Fatal(err)
	}
	const want = "2026-01-10T12:00:00+0000 user@host [/src] ls\n" +
		"2026-01-10T12:00:01+0000 user@host [/src] cat <<E\nweb srv 2026-01-09T12:00:00+0000 started\nE\n" +
		"2026-01-10T12:00:02+0000 user@host [/src] make\n" +
		"2026-01-10T12:00:03+0000 user@host [] echo '\n  1  2026-01-10T12:00:00+0000 rm x\n'\n" +
		"2026-01-10T12:00:05+0000 user@host [/up] back"
	if string(got) != want {
		t.Errorf("the commands should arrive after the upgrade.\nWanted: %s\nGot   : %s", want, got)
	}
}

// For older servers the user's own name is a pattern. They can not be told otherwise.
func TestQueryTellsIfNamesArePatterns(t *testing.T) {
	setServerDB(t)
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")
	var log strings.Builder
	conf.Log.SetOutput(&log)
	defer conf.Log.SetOutput(os.Stderr)
	query := func(qp conf.QueryParams) string {
		t.Helper()
		log.Reset()
		qp.Command = "%"
		conf.Operation, conf.QParams = conf.OP_QUERY, qp
		if _, err := clientStdout(t, ClientMode); err != nil {
			t.Fatal(err)
		}
		return log.String()
	}
	named := conf.QueryParams{Type: conf.QUERY, User: "web_1", Host: "host", LiteralUser: true, LiteralHost: true}
	startOlderServer(t, true)
	if got := query(named); !strings.Contains(got, "web_1") || !strings.Contains(got, "server is too old") {
		t.Errorf("a query should tell that it may find commands of others, got %q", got)
	}
	same := conf.QueryParams{Type: conf.QUERY, User: "web_1", Host: "web_1", LiteralUser: true}
	if got := query(same); !strings.Contains(got, "web_1") {
		t.Errorf("the host has the same name but is a pattern; the query should still tell, got %q", got)
	}
	for name, qp := range map[string]conf.QueryParams{
		"no wildcard": {Type: conf.QUERY, User: "web", Host: "host", LiteralUser: true, LiteralHost: true},
		"a pattern":   {Type: conf.QUERY, User: "web_1", Host: "host", LiteralHost: true},
		"a row id":    {Type: conf.QUERY_ROW, Kappa: 1, User: "web_1", Host: "host", LiteralUser: true, LiteralHost: true},
	} {
		if got := query(qp); got != "" {
			t.Errorf("%s: there is nothing to tell, got %q", name, got)
		}
	}
	startServer(t)
	if got := query(named); got != "" {
		t.Errorf("this server knows names, got %q", got)
	}
}
