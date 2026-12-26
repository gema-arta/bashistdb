package network

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	conf "github.com/andmarios/bashistdb/configuration"
)

// record returns a request as someone who listens to the network sees it. It is
// one of an older client, without a key for the reply.
func record(t *testing.T, msg Message) []byte {
	t.Helper()
	encrypted, err := encrypt(msg)
	if err != nil {
		t.Fatal(err)
	}
	return encrypted
}

// play sends a recorded request to the server and tells whether it replies.
func play(t *testing.T, recording []byte) bool {
	t.Helper()
	conn, err := net.Dial("tcp", conf.Address)
	if err != nil {
		t.Error(err)
		return false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if err := dispatch(conn, recording); err != nil {
		t.Error(err)
		return false
	}
	n, _ := conn.Read(make([]byte, 1))
	return n > 0
}

func TestServerTakesEachRequestOnce(t *testing.T) {
	setServerDB(t)
	startServer(t)
	history := func(line string) Message {
		return Message{Type: HISTORY, Payload: []byte(line), User: "user", Hostname: "host"}
	}
	expect := func(when, want string) {
		t.Helper()
		got, err := db.RunQuery(conf.QueryParams{Type: conf.QUERY, User: "%", Host: "%", Command: "%%", Format: conf.FORMAT_COMMAND_LINE})
		if err != nil || string(got) != want {
			t.Errorf("%s: wanted %q, got %q, %v", when, want, got, err)
		}
	}

	importing := record(t, history("  1  2026-01-10T12:00:00+0000 ls\n  2  2026-01-10T12:00:01+0000 secret\n"))
	deleting := record(t, Message{Type: QUERY, QParams: conf.QueryParams{Type: conf.DELETE, Rows: []int{2}}})
	query := record(t, usersQuery)
	if !play(t, query) || play(t, query) {
		t.Error("the server should reply to a query once")
	}
	if !play(t, importing) || !play(t, deleting) {
		t.Fatal("the server should reply the first time")
	}
	expect("the second command is deleted", "1 ls")

	if play(t, importing) {
		t.Error("the server should not reply to a recorded import")
	}
	expect("a deleted command should not come back", "1 ls")

	if !play(t, record(t, history("  3  2026-01-10T12:00:02+0000 important\n"))) {
		t.Fatal("the server should take a new import")
	}
	if play(t, deleting) {
		t.Error("the server should not reply to a recorded deletion")
	}
	expect("the command that got the row id of the deleted one should stay", "1 ls\n2 important")
}

func TestServerTakesOneOfManyCopies(t *testing.T) {
	setServerDB(t)
	startServer(t)
	for name, msg := range map[string]Message{
		"query":  usersQuery,
		"import": {Type: HISTORY, Payload: []byte("  1  2026-01-10T12:00:00+0000 ls\n"), User: "user", Hostname: "host"},
	} {
		recording := record(t, msg)
		var replies atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if play(t, recording) {
					replies.Add(1)
				}
			}()
		}
		wg.Wait()
		if n := replies.Load(); n != 1 {
			t.Errorf("%s: the server should reply to one of 8 copies sent at once, got %d replies", name, n)
		}
	}
}
