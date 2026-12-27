package network

import (
	"bytes"
	"context"
	"encoding/gob"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conf "github.com/andmarios/bashistdb/configuration"
)

// request sends a message to the test server and returns the reply as it
// travelled, still encrypted.
func request(t *testing.T, msg Message) []byte {
	t.Helper()
	encrypted, err := encrypt(msg)
	if err != nil {
		t.Fatal(err)
	}
	conn := connect(t, nil)
	if err := dispatch(conn, encrypted); err != nil {
		t.Fatal(err)
	}
	var reply []byte
	if _, err := receive(context.Background(), conn, func(_ context.Context, b []byte) (Message, error) {
		reply = b
		return Message{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	return reply
}

var usersQuery = Message{Type: QUERY, QParams: conf.QueryParams{Type: conf.QUERY_USERS, User: "%", Host: "%", Command: "%%"}}

func TestServerEncryptsReplyWithKeyOfRequest(t *testing.T) {
	setServerDB(t)
	startServer(t)
	msg := usersQuery
	msg.ReplyKey = newReplyKey()

	reply, ok, err := unseal(request(t, msg), msg.ReplyKey)
	if !ok || err != nil || reply.Type != RESULT || !bytes.HasPrefix(reply.Payload, []byte("Unique user")) {
		t.Errorf("the key of the request should open the reply, got ok %v, error %v, type %q, payload %q", ok, err, reply.Type, reply.Payload)
	}
}

func TestServerRepliesToClientsWithoutReplyKey(t *testing.T) {
	setServerDB(t)
	startServer(t)
	for name, key := range map[string][]byte{"no key": nil, "a key of the wrong size": []byte("short")} {
		msg := usersQuery
		msg.ReplyKey = key

		reply, err := decrypt(context.Background(), request(t, msg))
		if err != nil || reply.Type != RESULT || !bytes.HasPrefix(reply.Payload, []byte("Unique user")) {
			t.Errorf("%s: the passphrase should open the reply, got error %v, type %q, payload %q", name, err, reply.Type, reply.Payload)
		}
	}
}

// serveOnce takes the place of the server for one request and returns it.
func serveOnce(t *testing.T, reply func(request Message) ([]byte, error)) <-chan Message {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	conf.Address = l.Addr().String()
	requests := make(chan Message, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		msg, err := receive(context.Background(), conn, decrypt)
		if err != nil {
			return
		}
		requests <- msg
		if encrypted, err := reply(msg); err == nil {
			_ = dispatch(conn, encrypted)
		}
	}()
	return requests
}

func TestClientUnderstandsServersWithoutReplyKeys(t *testing.T) {
	conf.Key = []byte("test-key")
	serveOnce(t, func(Message) ([]byte, error) {
		return encrypt(Message{Type: RESULT, Payload: []byte("from an older server")})
	})
	reply, err := exchange(usersQuery)
	if err != nil || string(reply.Payload) != "from an older server" {
		t.Errorf("a reply encrypted with the passphrase should do, got %q, %v", reply.Payload, err)
	}
}

func TestClientSendsNewKeyWithEachRequest(t *testing.T) {
	conf.Key = []byte("test-key")
	var keys [2][]byte
	for i := range keys {
		requests := serveOnce(t, func(msg Message) ([]byte, error) { return encryptReply(Message{Type: RESULT}, msg.ReplyKey) })
		if _, err := exchange(usersQuery); err != nil {
			t.Fatal(err)
		}
		keys[i] = (<-requests).ReplyKey
		if len(keys[i]) != replyKeySize {
			t.Fatalf("a request should bring a key of %d bytes for the reply, got %d", replyKeySize, len(keys[i]))
		}
	}
	if bytes.Equal(keys[0], keys[1]) {
		t.Error("two requests should not share the key of their replies")
	}
}

func TestClientRefusesForgedReplies(t *testing.T) {
	conf.Key = []byte("test-key")
	for name, forge := range map[string]func(Message) ([]byte, error){
		"another key": func(Message) ([]byte, error) { return seal(Message{Type: RESULT}, newReplyKey()) },
		"a changed byte": func(msg Message) ([]byte, error) {
			b, err := encryptReply(Message{Type: RESULT}, msg.ReplyKey)
			b[len(b)-1] ^= 1
			return b, err
		},
		"next to nothing": func(Message) ([]byte, error) { return []byte("x"), nil },
	} {
		serveOnce(t, forge)
		if reply, err := exchange(usersQuery); err == nil {
			t.Errorf("a reply with %s should be refused, got %+v", name, reply)
		}
	}
}

func TestSealedMessagesDiffer(t *testing.T) {
	key := newReplyKey()
	a, errA := seal(Message{Type: RESULT}, key)
	b, errB := seal(Message{Type: RESULT}, key)
	if errA != nil || errB != nil || bytes.Equal(a[:nonceSize], b[:nonceSize]) {
		t.Errorf("each message needs a nonce of its own, errors: %v, %v", errA, errB)
	}
}

// A client that takes its own request for the reply would believe that its commands arrived.
func TestClientRefusesItsOwnRequestAsReply(t *testing.T) {
	conf.Key = []byte("test-key")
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
		defer func() { _ = conn.Close() }()
		var encrypted []byte
		if err := gob.NewDecoder(conn).Decode(&encrypted); err == nil {
			_ = dispatch(conn, encrypted)
		}
	}()
	reply, err := exchange(Message{Type: HISTORY, Payload: []byte("  1  2026-01-10T12:00:00+0000 ls\n")})
	if err == nil || !strings.Contains(err.Error(), "not a reply") {
		t.Errorf("the client should refuse it, got %q, %v", reply.Payload, err)
	}
}

// Somebody may have recorded what the server sent before its upgrade. Sent again,
// it would make the client believe that its commands arrived.
func TestClientRefusesRepliesFromBeforeTheUpgrade(t *testing.T) {
	setServerDB(t)
	before := conf.Sealed
	t.Cleanup(func() { conf.Sealed = before })
	conf.Sealed = filepath.Join(t.TempDir(), "sealed")
	conf.Outbox = filepath.Join(t.TempDir(), "outbox.sqlite3")

	startOlderServer(t, false)
	if err := importHistory(t, "  1  2026-01-10T12:00:00+0000 ls\n", "/"); err != nil {
		t.Errorf("a server that was not upgraded yet should do, got %v", err)
	}
	startServer(t)
	if err := importHistory(t, "  2  2026-01-10T12:00:01+0000 make\n", "/"); err != nil {
		t.Fatal(err)
	}

	startOlderServer(t, false) // Its replies look like the recorded ones.
	err := importHistory(t, "  3  2026-01-10T12:00:02+0000 precious\n", "/")
	if err == nil || !strings.Contains(err.Error(), conf.Sealed) || !strings.Contains(err.Error(), conf.Outbox) {
		t.Errorf("the client should refuse the reply, keep the command and name both files, got %v", err)
	}
	if err := os.Remove(conf.Sealed); err != nil {
		t.Fatal(err)
	}
	if err := importHistory(t, "  4  2026-01-10T12:00:03+0000 id\n", "/"); err != nil {
		t.Errorf("without the mark an older server should do again, got %v", err)
	}
}
