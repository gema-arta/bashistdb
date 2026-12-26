package network

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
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
	if _, err := db.AddFromBuffer(history, "user", "host", "", ""); err != nil {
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
	if n := loggedConnections(t); n != 1 {
		t.Errorf("a connection that proved to hold the key should be logged, got %d", n)
	}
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
